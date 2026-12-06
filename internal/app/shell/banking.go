package shell

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/MaMissaoui/Finglass/internal/app/accountsview"
	"github.com/MaMissaoui/Finglass/internal/app/banking"
	"github.com/MaMissaoui/Finglass/internal/app/connectiontest"
	"github.com/MaMissaoui/Finglass/internal/app/startup"
	"github.com/MaMissaoui/Finglass/internal/core/banksync"
	"github.com/MaMissaoui/Finglass/internal/core/civil"
	"github.com/MaMissaoui/Finglass/internal/core/db"
	"github.com/MaMissaoui/Finglass/internal/core/fintsgateway"
	"github.com/MaMissaoui/Finglass/internal/core/fintsprobe"
	"github.com/MaMissaoui/Finglass/internal/core/fintsproduct"
	"github.com/MaMissaoui/Finglass/internal/core/format"
	"github.com/MaMissaoui/Finglass/internal/core/i18n"
	"github.com/MaMissaoui/Finglass/internal/core/model"
	"github.com/MaMissaoui/Finglass/internal/core/privatefs"
	"github.com/MaMissaoui/Finglass/internal/core/secret"
	"github.com/MaMissaoui/Finglass/internal/fints"
	"github.com/MaMissaoui/Finglass/internal/fints/trace"
)

// OnlineSyncAvailable is the master switch (kill switch) for online sync. Each
// bank is additionally gated by its own unlock from a GO connection test. The
// real gateway is still selected only when this switch is on and
// fintsproduct.Present(); a build without the product id keeps the unavailable
// gateway and hides the sync controls.
const OnlineSyncAvailable = true

// OnlineSyncReady reports whether online sync can run in this build: the
// master switch is on and a FinTS product id is linked.
func OnlineSyncReady() bool {
	return OnlineSyncAvailable && onlineSyncProductPresent()
}

// onlineSyncProductPresent is the product-id seam for the sync controls only.
// Production reads fintsproduct.Present; tests may override it. The gateway
// selection never reads it: the real gateway is built only when the build
// really links a product id, so the seam cannot make a test dial a bank.
var onlineSyncProductPresent = fintsproduct.Present

// SetOnlineSyncProductPresentForTest overrides the product-id presence check
// of OnlineSyncReady (the sync controls) and returns a restore function. Tests
// only; it never changes which gateway is built.
func SetOnlineSyncProductPresentForTest(present bool) func() {
	previous := onlineSyncProductPresent
	onlineSyncProductPresent = func() bool { return present }
	return func() { onlineSyncProductPresent = previous }
}

// connectionTestProductVersion is the HKVVB product version the connection
// test and the sync adapter send.
const connectionTestProductVersion = "0.4"

// connectionTestTransportFactory is the shell's seam for the test transport.
type connectionTestTransportFactory = connectiontest.TransportFactory

// Trace kinds of the one in-memory trace slot.
const (
	traceKindSync = "sync"
	traceKindTest = "test"
)

// lastTraceState is one bank's last sync or connection test redacted trace,
// kept in memory only.
type lastTraceState struct {
	trace  []byte
	blz    string
	kind   string
	bankID model.BankConnectionID
}

// syncTraceSink holds the recorder of the bank whose sync is running. A new
// recorder replaces the previous one, so only the last transport's trace is
// kept; take returns one bank's trace and starts the next bank fresh.
type syncTraceSink struct {
	recorder atomic.Pointer[trace.Recorder]
}

// wrap records inner for one sync.
func (s *syncTraceSink) wrap(inner fints.Transport) fints.Transport {
	recorder := trace.NewRecorder(inner)
	s.recorder.Store(recorder)
	return recorder
}

// bytes writes the recorded trace, or returns nil when no exchange happened.
func (s *syncTraceSink) bytes() []byte {
	recorder := s.recorder.Load()
	if recorder == nil || recorder.Len() == 0 {
		return nil
	}
	var buffer bytes.Buffer
	_, _ = recorder.WriteTo(&buffer)
	return buffer.Bytes()
}

// take writes the recorded trace and detaches the recorder, so the next bank
// in a "Sync all" run starts with a fresh sink.
func (s *syncTraceSink) take() []byte {
	recorder := s.recorder.Swap(nil)
	if recorder == nil || recorder.Len() == 0 {
		return nil
	}
	var buffer bytes.Buffer
	_, _ = recorder.WriteTo(&buffer)
	return buffer.Bytes()
}

// selectGateway picks the real FinTS gateway only when the build enables online
// sync and links a product id. newReal is called only in that case.
func selectGateway(
	available, productPresent bool,
	language i18n.Language,
	newReal func() banksync.FinTsGateway,
) banksync.FinTsGateway {
	if available && productPresent && newReal != nil {
		if gateway := newReal(); gateway != nil {
			return gateway
		}
	}
	return banksync.NewUnavailableGateway(language)
}

// bankingJob is one blocking banking call prepared under the session mutex and
// run after it.
type bankingJob struct {
	generation uint64
	database   *db.Database
	service    *banksync.BankingService
	bridge     *banking.PromptBridge
	busy       accountsview.Busy
	pending    *banking.BankingState
	accounts   *accountsview.AccountsState
	work       func(context.Context, *db.Database, *banksync.BankingService, *banking.BankingState)
	// keepLive keeps a sync claimed after this action's snapshot was taken.
	keepLive bool
	// refreshDashboard starts a Dashboard load after the job. A sync changes
	// balances and bookings, so the Dashboard reloads like the Accounts page.
	refreshDashboard bool
	// mergeOnly keeps the live sync fields and merges only the freshly loaded
	// bank list, as banking::load does.
	mergeOnly bool
	// traceUpdates replaces these banks' in-memory trace slots after the job,
	// even when a trace is empty (a new sync or test started).
	traceUpdates map[model.BankConnectionID]lastTraceState
	// captureSyncTrace makes the job record its sync's trace into traceSink.
	captureSyncTrace bool
	// syncAllTraces makes each bank of a "Sync all" run end its own sink.
	syncAllTraces bool
	traceSink     *syncTraceSink
	traceKind     string
	traceBankID   model.BankConnectionID
	traceBLZ      string
	// removeTrace drops the removed bank's trace slot after the job.
	removeTrace       bool
	removeTraceBankID model.BankConnectionID
}

// setTrace records one bank's trace update for after the job.
func (j *bankingJob) setTrace(state lastTraceState) {
	if j == nil {
		return
	}
	if j.traceUpdates == nil {
		j.traceUpdates = make(map[model.BankConnectionID]lastTraceState)
	}
	j.traceUpdates[state.bankID] = state
}

// bankingServiceLocked builds the service: the gateway selected by
// selectGateway, the session's
// one credential store, the profile folder and the product id linked into the
// build (empty when absent). The caller holds the session mutex.
func (s *Session) bankingServiceLocked(language i18n.Language) (*banksync.BankingService, bool) {
	return s.bankingServiceWithTraceLocked(language, nil)
}

// bankingServiceWithTraceLocked is bankingServiceLocked with a trace sink for a
// sync. The caller holds the session mutex.
func (s *Session) bankingServiceWithTraceLocked(
	language i18n.Language,
	sink *syncTraceSink,
) (*banksync.BankingService, bool) {
	dir, err := s.paths.ProfileDir(startup.SlugKey(s.slug))
	if err != nil {
		return nil, false
	}
	gateway := selectGateway(OnlineSyncAvailable, fintsproduct.Present(), language, func() banksync.FinTsGateway {
		options := make([]fintsgateway.Option, 0, 1)
		if sink != nil {
			options = append(options, fintsgateway.WithTransportWrapper(sink.wrap))
		}
		return fintsgateway.New(options...)
	})
	if s.gatewayFactory != nil {
		gateway = s.gatewayFactory(language)
	} else if s.syncGatewayFactory != nil && sink != nil {
		gateway = s.syncGatewayFactory(language, sink)
	}
	productID, _ := fintsproduct.ID()
	client := banksync.NewFinTsClient(gateway, dir, productID, s.credentials).WithLanguage(language)
	return banksync.NewBankingService(client), true
}

// newLiveBridge builds a bridge whose onChange notifies the listeners only
// while it is the session's live bridge: a torn-down profile's bridge never
// reaches the next profile's dialogs. The
// identity check reads s.bridge under the mutex; s.bridge is only swapped in the
// critical sections of newSession, Teardown and TeardownToUnlock. The caller
// need not hold the mutex.
func (s *Session) newLiveBridge() *banking.PromptBridge {
	var bridge *banking.PromptBridge
	bridge = banking.NewPromptBridge(PromptTimeout, func() {
		s.mu.Lock()
		live := s.bridge == bridge
		s.mu.Unlock()
		if live {
			s.notify(Change{Page: "banking-prompt"})
		}
	})
	return bridge
}

// BankingState returns a deep copy of the bank-login state.
func (s *Session) BankingState() banking.BankingState {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.banking == nil {
		return banking.BankingState{}
	}
	return *s.banking.Clone()
}

// BankingLoad loads the bank list on a worker, as banking::load does.
func (s *Session) BankingLoad() {
	s.mu.Lock()
	job := s.beginBankingJobLocked(false, func(
		ctx context.Context,
		database *db.Database,
		service *banksync.BankingService,
		state *banking.BankingState,
	) {
		_ = state.Refresh(ctx, database, service)
	})
	if job != nil {
		job.mergeOnly = true
	}
	s.mu.Unlock()
	s.startBankingJob(job)
}

// BankingRefresh reloads the bank list on a worker.
func (s *Session) BankingRefresh() {
	s.BankingLoad()
}

// beginBankingJobLocked prepares a banking job on a clone of the state. The
// caller holds the session mutex and starts the returned job after releasing
// it.
func (s *Session) beginBankingJobLocked(
	keepLive bool,
	work func(context.Context, *db.Database, *banksync.BankingService, *banking.BankingState),
) *bankingJob {
	if s.db == nil || s.banking == nil {
		return nil
	}
	service, ok := s.bankingServiceLocked(s.language)
	if !ok {
		return nil
	}
	generation, ok := s.beginJobLocked()
	if !ok {
		return nil
	}
	pending := s.banking.Clone()
	pending.Language = s.language
	accounts := s.accounts.Clone()
	return &bankingJob{
		generation: generation,
		database:   s.db,
		service:    service,
		bridge:     s.bridge,
		busy:       s.profileBusy,
		pending:    pending,
		accounts:   &accounts,
		work:       work,
		keepLive:   keepLive,
	}
}

// beginBankingActionLocked prepares a banking action: the work runs on a clone,
// the account rows reload afterwards and a sync claimed meanwhile keeps its
// fields.
func (s *Session) beginBankingActionLocked(
	work func(context.Context, *db.Database, *banksync.BankingService, *banking.BankingState),
) *bankingJob {
	return s.beginBankingJobLocked(true, work)
}

// startBankingJob runs a prepared banking job.
func (s *Session) startBankingJob(job *bankingJob) {
	if job == nil {
		return
	}
	go s.runBankingJob(job)
}

func (s *Session) runBankingJob(job *bankingJob) {
	ctx := context.Background()
	job.work(ctx, job.database, job.service, job.pending)
	if job.captureSyncTrace {
		if job.syncAllTraces {
			if job.traceBankID != 0 {
				raw := job.traceSink.take()
				job.setTrace(lastTraceState{
					trace:  raw,
					blz:    job.traceBLZ,
					kind:   job.traceKind,
					bankID: job.traceBankID,
				})
			}
		} else {
			raw := job.traceSink.bytes()
			job.setTrace(lastTraceState{
				trace:  raw,
				blz:    job.traceBLZ,
				kind:   job.traceKind,
				bankID: job.traceBankID,
			})
		}
	}
	if job.accounts != nil {
		_ = job.accounts.LoadAccounts(ctx, job.database)
	}

	s.mu.Lock()
	current := s.jobs.IsCurrent(job.generation)
	var dashboardJob *pageJob
	if current {
		for _, update := range job.traceUpdates {
			s.setLastTraceLocked(update)
		}
		if job.removeTrace {
			s.removeLastTraceLocked(job.removeTraceBankID)
		}
		traces := s.lastTraceListLocked()
		if job.mergeOnly && s.banking != nil {
			s.banking.Language = job.pending.Language
			s.banking.Banks = append([]banking.BankItem(nil), job.pending.Banks...)
			s.banking.CanRememberPin = job.pending.CanRememberPin
			s.banking.Traces = traces
		} else {
			if job.keepLive {
				s.keepLiveSyncFieldsLocked(job.pending)
			}
			job.pending.Traces = traces
			s.banking = job.pending
		}
		if job.accounts != nil {
			s.accounts = job.accounts
		}
		if job.refreshDashboard {
			dashboardJob = s.beginDashboardOpenLocked()
		}
	}
	s.jobs.EndGeneration(job.generation)
	s.mu.Unlock()

	if current {
		s.notifyBanking()
		s.startPageJob(dashboardJob)
	}
}

// refuseBankingIfSyncingLocked publishes the refuse-while-syncing error. The
// caller holds the session mutex and notifies after releasing it.
func (s *Session) refuseBankingIfSyncingLocked() bool {
	if s.banking == nil || !s.banking.IsSyncing() {
		return false
	}
	message := i18n.Text(s.language, i18n.ErrorConnectionBusy)
	s.banking.Error = &message
	return true
}

// notifyBanking publishes a bank-login change. The Accounts page re-renders
// too, because the publish applies the banking fields to the page.
func (s *Session) notifyBanking() {
	s.notify(Change{Page: "banking"})
	s.notify(Change{Page: "accounts"})
}

// notifyBankingAndAccounts publishes a change that touched both states. The
// notification is the same as notifyBanking; the name keeps the call sites
// readable.
func (s *Session) notifyBankingAndAccounts() {
	s.notifyBanking()
}

// keepLiveSyncFieldsLocked keeps the live sync fields across an action. The
// caller holds the session mutex.
func (s *Session) keepLiveSyncFieldsLocked(result *banking.BankingState) {
	if result == nil || s.banking == nil {
		return
	}
	result.SyncingBank = copyBankConnectionID(s.banking.SyncingBank)
	result.SyncStep = copyString(s.banking.SyncStep)
	result.SyncAll = copySyncAll(s.banking.SyncAll)
}

// mergeBanksLocked merges the bank list after an Accounts action that added or
// removed a bank. The caller holds the session mutex.
func (s *Session) mergeBanksLocked(accounts *accountsview.AccountsState) {
	if accounts == nil || s.banking == nil {
		return
	}
	kept := make([]banking.BankItem, 0, len(accounts.BankAccesses))
	for _, item := range s.banking.Banks {
		if accountsHasBank(accounts, item.ID) {
			kept = append(kept, item)
		}
	}
	for _, access := range accounts.BankAccesses {
		if bankingHasBank(kept, access.ID) {
			continue
		}
		kept = append(kept, banking.BankItem{
			ID:               access.ID,
			BankName:         access.BankName,
			BLZ:              access.BLZ,
			UserID:           access.UserID,
			ServerURL:        cloneStringPointer(access.ServerURL),
			Offline:          access.Offline,
			IncludeInSyncAll: access.IncludeInSyncAll,
			SyncUnlocked:     false,
			SyncFrom:         cloneCivilDate(access.SyncFrom),
			LastSync:         cloneTimePointer(access.LastSync),
			HasSavedPin:      false,
			CanTestConnection: access.ServerURL != nil &&
				strings.TrimSpace(*access.ServerURL) != "",
		})
	}
	s.banking.Banks = kept
}

func accountsHasBank(accounts *accountsview.AccountsState, id model.BankConnectionID) bool {
	for _, access := range accounts.BankAccesses {
		if access.ID == id {
			return true
		}
	}
	return false
}

func bankingHasBank(banks []banking.BankItem, id model.BankConnectionID) bool {
	for _, item := range banks {
		if item.ID == id {
			return true
		}
	}
	return false
}

// BankingOpenAddBank opens the online add-bank dialog, as banking::open_add_bank
// does.
func (s *Session) BankingOpenAddBank() {
	s.mu.Lock()
	if s.refuseBankingIfSyncingLocked() {
		s.mu.Unlock()
		s.notifyBanking()
		return
	}
	if s.banking != nil {
		s.banking.ClearMessages()
	}
	s.accounts.ClearMessages()
	s.accountsDialog = AccountsDialogState{Kind: "add-bank"}
	s.mu.Unlock()
	s.notifyBankingAndAccounts()
}

// BankingSubmitAddOnlineBank validates and stores an online bank login, as
// banking::submit_add_online_bank does. Validation errors stay in the dialog.
func (s *Session) BankingSubmitAddOnlineBank(
	name string,
	blz string,
	bic string,
	userID string,
	serverURL string,
) {
	s.mu.Lock()
	if s.refuseBankingIfSyncingLocked() {
		s.mu.Unlock()
		s.notifyBanking()
		return
	}
	if s.banking == nil {
		s.mu.Unlock()
		return
	}
	if fieldError := s.banking.ValidateBankAccess(name, blz); fieldError != nil {
		s.accountsDialog.ErrorText = fieldError.Message
		s.accountsDialog.ErrorField = fieldError.Field
		s.mu.Unlock()
		s.notifyBankingAndAccounts()
		return
	}
	if fieldError := s.banking.ValidateServerURL(serverURL); fieldError != nil {
		s.accountsDialog.ErrorText = fieldError.Message
		s.accountsDialog.ErrorField = fieldError.Field
		s.mu.Unlock()
		s.notifyBankingAndAccounts()
		return
	}
	s.closeAccountsDialogLocked()
	job := s.beginBankingActionLocked(func(
		ctx context.Context,
		database *db.Database,
		service *banksync.BankingService,
		state *banking.BankingState,
	) {
		_ = state.AddBankAccess(ctx, database, service, name, blz, bic, userID, serverURL)
	})
	s.mu.Unlock()
	s.startBankingJob(job)
}

// BankingSubmitConnection saves the connection dialog, as
// banking::submit_connection does. An offline bank only gets a new name.
// pinForgetAfter is optional; when present it must be "1" or "2".
func (s *Session) BankingSubmitConnection(
	bankID int,
	name string,
	blz string,
	userID string,
	serverURL string,
	pinForgetAfter ...string,
) {
	pinForgetAfterValue := ""
	if len(pinForgetAfter) > 0 {
		pinForgetAfterValue = pinForgetAfter[0]
	}
	s.mu.Lock()
	if pinForgetAfterValue != "" && pinForgetAfterValue != "1" && pinForgetAfterValue != "2" {
		s.accountsDialog.ErrorText = i18n.Text(s.language, i18n.ErrorUnexpected)
		s.accountsDialog.ErrorField = ""
		s.mu.Unlock()
		s.notifyBankingAndAccounts()
		return
	}
	if s.refuseBankingIfSyncingLocked() {
		s.mu.Unlock()
		s.notifyBanking()
		return
	}
	offline := false
	if bank := s.accountsBankLocked(bankID); bank != nil {
		offline = bank.Offline
	}
	if s.banking == nil {
		s.mu.Unlock()
		return
	}
	if offline {
		if strings.TrimSpace(name) == "" {
			s.accountsDialog.ErrorText = i18n.Text(s.language, i18n.BankNameRequired)
			s.accountsDialog.ErrorField = banking.FieldName
			s.mu.Unlock()
			s.notifyBankingAndAccounts()
			return
		}
	} else {
		if fieldError := s.banking.ValidateBankAccess(name, blz); fieldError != nil {
			s.accountsDialog.ErrorText = fieldError.Message
			s.accountsDialog.ErrorField = fieldError.Field
			s.mu.Unlock()
			s.notifyBankingAndAccounts()
			return
		}
		if fieldError := s.banking.ValidateServerURL(serverURL); fieldError != nil {
			s.accountsDialog.ErrorText = fieldError.Message
			s.accountsDialog.ErrorField = fieldError.Field
			s.mu.Unlock()
			s.notifyBankingAndAccounts()
			return
		}
	}
	s.closeAccountsDialogLocked()
	id := model.BankConnectionID(bankID)
	job := s.beginBankingActionLocked(func(
		ctx context.Context,
		database *db.Database,
		service *banksync.BankingService,
		state *banking.BankingState,
	) {
		previousOption := service.PinForgetAfter(ctx, database, id)
		updateErr := state.UpdateConnection(ctx, database, service, id, name, blz, userID, serverURL)
		if updateErr != nil || pinForgetAfterValue == "" {
			return
		}
		if err := service.SavePinForgetAfter(
			ctx,
			database,
			id,
			pinForgetAfterValue,
			previousOption,
		); err != nil {
			state.Message = nil
			message := err.Error()
			state.Error = &message
		}
	})
	s.mu.Unlock()
	s.startBankingJob(job)
}

// BankingForgetPin forgets the remembered PIN of an online bank.
func (s *Session) BankingForgetPin(bankID int) {
	s.mu.Lock()
	if s.refuseBankingIfSyncingLocked() {
		s.mu.Unlock()
		s.notifyBanking()
		return
	}
	id := model.BankConnectionID(bankID)
	job := s.beginBankingActionLocked(func(
		ctx context.Context,
		database *db.Database,
		service *banksync.BankingService,
		state *banking.BankingState,
	) {
		_ = state.ForgetPin(ctx, database, service, id)
	})
	s.mu.Unlock()
	s.startBankingJob(job)
}

// BankingSetIncludeInSyncAll toggles whether id takes part in "Sync all".
func (s *Session) BankingSetIncludeInSyncAll(bankID int) {
	s.mu.Lock()
	if s.refuseBankingIfSyncingLocked() {
		s.mu.Unlock()
		s.notifyBanking()
		return
	}
	id := model.BankConnectionID(bankID)
	include := false
	if s.banking != nil {
		for _, item := range s.banking.Banks {
			if item.ID == id {
				include = !item.IncludeInSyncAll
				break
			}
		}
	}
	job := s.beginBankingActionLocked(func(
		ctx context.Context,
		database *db.Database,
		service *banksync.BankingService,
		state *banking.BankingState,
	) {
		_ = state.SetIncludeInSyncAll(ctx, database, service, id, include)
	})
	s.mu.Unlock()
	s.startBankingJob(job)
}

// BankingClearHistory drops a bank's stored history start.
func (s *Session) BankingClearHistory(bankID int) {
	s.mu.Lock()
	if s.refuseBankingIfSyncingLocked() {
		s.mu.Unlock()
		s.notifyBanking()
		return
	}
	s.closeAccountsDialogLocked()
	id := model.BankConnectionID(bankID)
	job := s.beginBankingActionLocked(func(
		ctx context.Context,
		database *db.Database,
		service *banksync.BankingService,
		state *banking.BankingState,
	) {
		_ = state.ClearSyncFrom(ctx, database, service, id)
	})
	s.mu.Unlock()
	s.startBankingJob(job)
}

// BankingSubmitHistory validates the date, closes the dialog and starts a
// history sync, as banking::submit_history does.
func (s *Session) BankingSubmitHistory(bankID int, input string) {
	s.mu.Lock()
	if s.refuseBankingIfSyncingLocked() {
		s.mu.Unlock()
		s.notifyBanking()
		return
	}
	date, ok := format.ParseDate(input)
	if !ok {
		s.accountsDialog.ErrorText = i18n.Text(s.language, i18n.ErrorSyncFromDateInvalid)
		s.accountsDialog.ErrorField = ""
		s.mu.Unlock()
		s.notifyBankingAndAccounts()
		return
	}
	today := s.today()
	if s.banking == nil {
		s.mu.Unlock()
		return
	}
	if message := s.banking.ValidateSyncFrom(input, today); message != nil {
		s.accountsDialog.ErrorText = *message
		s.accountsDialog.ErrorField = ""
		s.mu.Unlock()
		s.notifyBankingAndAccounts()
		return
	}
	if s.db == nil || s.bridge == nil {
		s.mu.Unlock()
		return
	}
	id := model.BankConnectionID(bankID)
	traceBLZ := ""
	if bank := s.bankingBankLocked(bankID); bank != nil {
		traceBLZ = bank.BLZ
	}
	sink := &syncTraceSink{}
	service, serviceOK := s.bankingServiceWithTraceLocked(s.language, sink)
	generation, jobOK := s.beginJobLocked()
	if !serviceOK || !jobOK {
		if jobOK {
			s.jobs.EndGeneration(generation)
		}
		s.mu.Unlock()
		return
	}
	s.closeAccountsDialogLocked()
	if !s.banking.BeginHistoryFrom(id, date, today) {
		s.jobs.EndGeneration(generation)
		s.mu.Unlock()
		s.notifyBanking()
		return
	}
	s.clearLastTraceLocked(traceKindSync, id)
	pending := s.banking.Clone()
	accounts := s.accounts.Clone()
	bridge := s.bridge
	busy := s.profileBusy
	database := s.db
	job := &bankingJob{
		generation:       generation,
		database:         database,
		service:          service,
		bridge:           bridge,
		busy:             busy,
		pending:          pending,
		accounts:         &accounts,
		keepLive:         false,
		refreshDashboard: true,
		captureSyncTrace: true,
		traceSink:        sink,
		traceKind:        traceKindSync,
		traceBankID:      id,
		traceBLZ:         traceBLZ,
		work: func(
			ctx context.Context,
			database *db.Database,
			service *banksync.BankingService,
			state *banking.BankingState,
		) {
			state.RunHistoryFrom(ctx, database, service, bridge, &busy, id, date, today)
		},
	}
	s.mu.Unlock()
	s.notifyBanking()
	s.startBankingJob(job)
}

// BankingStartSync starts one bank's sync on a worker; the claim happens on the
// calling side, as banking::start_sync does.
func (s *Session) BankingStartSync(bankID int) {
	s.mu.Lock()
	if s.db == nil || s.bridge == nil || s.banking == nil {
		s.mu.Unlock()
		return
	}
	id := model.BankConnectionID(bankID)
	traceBLZ := ""
	if bank := s.bankingBankLocked(bankID); bank != nil {
		traceBLZ = bank.BLZ
	}
	sink := &syncTraceSink{}
	service, serviceOK := s.bankingServiceWithTraceLocked(s.language, sink)
	generation, jobOK := s.beginJobLocked()
	if !serviceOK || !jobOK {
		if jobOK {
			s.jobs.EndGeneration(generation)
		}
		s.mu.Unlock()
		return
	}
	if !s.banking.BeginSync(id) {
		s.jobs.EndGeneration(generation)
		s.mu.Unlock()
		s.notifyBanking()
		return
	}
	s.clearLastTraceLocked(traceKindSync, id)
	pending := s.banking.Clone()
	accounts := s.accounts.Clone()
	bridge := s.bridge
	busy := s.profileBusy
	database := s.db
	today := s.today()
	job := &bankingJob{
		generation:       generation,
		database:         database,
		service:          service,
		bridge:           bridge,
		busy:             busy,
		pending:          pending,
		accounts:         &accounts,
		refreshDashboard: true,
		captureSyncTrace: true,
		traceSink:        sink,
		traceKind:        traceKindSync,
		traceBankID:      id,
		traceBLZ:         traceBLZ,
		work: func(
			ctx context.Context,
			database *db.Database,
			service *banksync.BankingService,
			state *banking.BankingState,
		) {
			state.RunSync(ctx, database, service, bridge, &busy, id, today)
		},
	}
	s.mu.Unlock()
	s.notifyBanking()
	s.startBankingJob(job)
}

// BankingStartSyncAll starts "Sync all" on a worker, as banking::start_sync_all
// does.
func (s *Session) BankingStartSyncAll() {
	s.mu.Lock()
	if s.db == nil || s.bridge == nil || s.banking == nil {
		s.mu.Unlock()
		return
	}
	sink := &syncTraceSink{}
	service, serviceOK := s.bankingServiceWithTraceLocked(s.language, sink)
	generation, jobOK := s.beginJobLocked()
	if !serviceOK || !jobOK {
		if jobOK {
			s.jobs.EndGeneration(generation)
		}
		s.mu.Unlock()
		return
	}
	if !s.banking.BeginSyncAll() {
		s.jobs.EndGeneration(generation)
		s.mu.Unlock()
		s.notifyBanking()
		return
	}
	// Each bank's trace slot is replaced as its turn comes; only the last
	// test's messages go now.
	s.clearConnectionTestHintsLocked()
	pending := s.banking.Clone()
	accounts := s.accounts.Clone()
	bridge := s.bridge
	busy := s.profileBusy
	database := s.db
	today := s.today()
	var job *bankingJob
	job = &bankingJob{
		generation:       generation,
		database:         database,
		service:          service,
		bridge:           bridge,
		busy:             busy,
		pending:          pending,
		accounts:         &accounts,
		refreshDashboard: true,
		captureSyncTrace: true,
		syncAllTraces:    true,
		traceSink:        sink,
		traceKind:        traceKindSync,
		work: func(
			ctx context.Context,
			database *db.Database,
			service *banksync.BankingService,
			state *banking.BankingState,
		) {
			state.RunSyncAll(ctx, database, service, bridge, &busy, today, func(current *banking.BankingState) {
				if current.SyncAll != nil {
					bankID := current.SyncAll.BankID
					if job.traceBankID != 0 {
						raw := job.traceSink.take()
						job.setTrace(lastTraceState{
							trace:  raw,
							blz:    job.traceBLZ,
							kind:   job.traceKind,
							bankID: job.traceBankID,
						})
					}
					job.traceBankID = bankID
					job.traceBLZ = ""
					for _, bank := range pending.Banks {
						if bank.ID == bankID {
							job.traceBLZ = bank.BLZ
							break
						}
					}
					job.setTrace(lastTraceState{kind: job.traceKind, bankID: bankID})
				}
				s.mu.Lock()
				stillCurrent := s.jobs.IsCurrent(generation)
				if stillCurrent && s.banking != nil {
					s.banking.SyncAll = copySyncAll(current.SyncAll)
					s.banking.SyncingBank = copyBankConnectionID(current.SyncingBank)
					s.banking.SyncStep = copyString(current.SyncStep)
				}
				s.mu.Unlock()
				if stillCurrent {
					s.notifyBanking()
				}
			})
		},
	}
	s.mu.Unlock()
	s.notifyBanking()
	s.startBankingJob(job)
}

// BankingTestConnection runs the read-only connection test for one bank on a
// worker. It is refused while a sync or another test runs. The PIN and (when
// the build has no linked id) the product id are asked through the live bridge.
func (s *Session) BankingTestConnection(bankID int) {
	s.mu.Lock()
	if s.db == nil || s.bridge == nil || s.banking == nil {
		s.mu.Unlock()
		return
	}
	if s.banking.IsBusy() {
		s.setBankingErrorLocked(i18n.ErrorConnectionBusy)
		s.mu.Unlock()
		s.notifyBanking()
		return
	}
	bank := s.bankingBankLocked(bankID)
	if bank == nil {
		s.setBankingErrorLocked(i18n.ErrorBankConnectionNotFound)
		s.mu.Unlock()
		s.notifyBanking()
		return
	}
	if !bank.CanTestConnection {
		s.setBankingErrorLocked(i18n.ErrorNoFintsServer)
		s.mu.Unlock()
		s.notifyBanking()
		return
	}

	id := model.BankConnectionID(bankID)
	bankName := bank.BankName
	blz := bank.BLZ
	userID := bank.UserID
	serverURL := ""
	if bank.ServerURL != nil {
		serverURL = *bank.ServerURL
	}
	bridge := s.bridge
	today := s.today()
	factory := s.connectionTestFactory
	if factory == nil {
		factory = connectiontest.DefaultTransportFactory
	}
	// The product id is a release secret. It is read here and wiped by
	// connectiontest.Run after this one test.
	var linkedProductID *secret.Text
	if value, ok := fintsproduct.ID(); ok {
		linkedProductID = secret.NewText([]byte(value))
	}

	running := &banking.ConnectionTestResult{BankID: id, Running: true}
	var job *bankingJob
	job = s.beginBankingActionLocked(func(
		ctx context.Context,
		database *db.Database,
		service *banksync.BankingService,
		state *banking.BankingState,
	) {
		productID := linkedProductID
		if productID == nil {
			productID = bridge.AskProductID()
			if productID == nil {
				state.ConnectionTest = cancelledConnectionTestResult(state.Language, id)
				job.setTrace(lastTraceState{kind: traceKindTest, bankID: id})
				return
			}
		}

		outcome := connectiontest.Run(ctx, connectiontest.Input{
			BankName:    bankName,
			BLZ:         blz,
			UserID:      userID,
			ServerURL:   serverURL,
			ProductID:   productID,
			Interaction: bridge,
			SavedPin: func() *secret.Text {
				var saved *secret.Text
				job.busy.Run(func() {
					saved = service.StoredPinForTest(ctx, database, id)
				})
				return saved
			},
			Factory:        factory,
			Today:          today,
			ProductVersion: connectionTestProductVersion,
			Language:       state.Language,
		})
		savedPinForgotten := false
		savedPinRejectedOnce := false
		if outcome.Go {
			job.busy.Run(func() { service.ResetPinRejections(ctx, database, id) })
		} else if outcome.UsedSavedPin {
			failure := banksync.PinFailureFromCodes(
				outcome.Codes,
				outcome.Kind == fintsprobe.NoGoLoginRejected,
				outcome.Kind == fintsprobe.NoGoOther && outcome.Other == "TanRejected",
			)
			result := banksync.PinFailureIgnored
			job.busy.Run(func() {
				result = service.ApplyPinFailure(ctx, database, id, failure)
			})
			savedPinForgotten = result == banksync.PinFailureRemoved
			savedPinRejectedOnce = result == banksync.PinFailureCounted
		}
		applySyncUnlock(ctx, database, service, &job.busy, id, blz, userID, serverURL, today, outcome)
		if action := connectiontest.SyncUnlockActionFor(outcome); action != connectiontest.SyncUnlockUnchanged {
			_ = state.Refresh(ctx, database, service)
		}
		job.setTrace(lastTraceState{
			trace:  append([]byte(nil), outcome.Trace...),
			blz:    blz,
			kind:   traceKindTest,
			bankID: id,
		})
		state.ConnectionTest = &banking.ConnectionTestResult{
			BankID:               id,
			Go:                   outcome.Go,
			Verdict:              connectionTestVerdictFor(outcome),
			Reason:               connectionTestReason(state.Language, outcome),
			Kind:                 connectionTestKindName(outcome.Kind),
			Other:                outcome.Other,
			Codes:                append([]string(nil), outcome.Codes...),
			Messages:             connectionTestMessages(outcome.Messages),
			Probed:               outcome.Probed,
			Skipped:              outcome.Skipped,
			StrongSync:           outcome.StrongSync,
			StrongSyncTAN:        outcome.StrongSyncTAN,
			UsedSavedPin:         outcome.UsedSavedPin,
			SavedPinForgotten:    savedPinForgotten,
			SavedPinRejectedOnce: savedPinRejectedOnce,
		}
	})
	if job == nil {
		if linkedProductID != nil {
			linkedProductID.Wipe()
		}
		s.mu.Unlock()
		return
	}
	job.pending.ConnectionTest = &banking.ConnectionTestResult{BankID: id, Running: true}
	s.banking.ConnectionTest = running
	s.replaceLastTraceLocked(traceKindTest, id)
	s.mu.Unlock()
	s.notifyBanking()
	s.startBankingJob(job)
}

// BankingSaveConnectionTrace asks where to save one bank's last redacted sync
// or connection test trace and writes it with mode 0600. The path never appears
// in an error.
func (s *Session) BankingSaveConnectionTrace(bankID int) {
	s.mu.Lock()
	if s.db == nil || s.banking == nil {
		s.mu.Unlock()
		return
	}
	id := model.BankConnectionID(bankID)
	trace := append([]byte(nil), s.lastTraces[id].trace...)
	blz := s.lastTraces[id].blz
	if len(trace) == 0 {
		s.setBankingErrorLocked(i18n.ErrorNoConnectionTrace)
		s.mu.Unlock()
		s.notifyBanking()
		return
	}
	dialogs := s.fileDialogs
	language := s.language
	var now time.Time
	if s.clock != nil {
		now = s.clock()
	}
	defaultName := connectionTraceFileName(blz, now)

	job := s.beginBankingActionLocked(func(
		_ context.Context,
		_ *db.Database,
		_ *banksync.BankingService,
		state *banking.BankingState,
	) {
		if dialogs == nil {
			state.Message = nil
			message := i18n.Text(language, i18n.ErrorConnectionTrace)
			state.Error = &message
			return
		}
		path, ok := dialogs.SaveTrace(i18n.Text(language, i18n.SaveConnectionTrace), defaultName)
		if !ok {
			return
		}
		if err := writeConnectionTrace(path, trace); err != nil {
			state.Message = nil
			message := i18n.Text(language, i18n.ErrorConnectionTrace)
			state.Error = &message
			return
		}
		state.Error = nil
		message := i18n.Text(language, i18n.MessageConnectionTraceSaved)
		state.Message = &message
	})
	s.mu.Unlock()
	s.startBankingJob(job)
}

// setLastTraceLocked replaces one bank's in-memory trace slot and wipes the
// bytes of the trace it replaces. The caller holds the session mutex.
func (s *Session) setLastTraceLocked(state lastTraceState) {
	if s.lastTraces == nil {
		s.lastTraces = make(map[model.BankConnectionID]lastTraceState)
	}
	if previous, ok := s.lastTraces[state.bankID]; ok {
		clear(previous.trace)
	}
	s.lastTraces[state.bankID] = state
}

// removeLastTraceLocked drops one bank's trace slot and wipes its bytes. The
// caller holds the session mutex.
func (s *Session) removeLastTraceLocked(bankID model.BankConnectionID) {
	if previous, ok := s.lastTraces[bankID]; ok {
		clear(previous.trace)
		delete(s.lastTraces, bankID)
	}
}

// clearLastTracesLocked drops every bank's trace slot and wipes the bytes. The
// caller holds the session mutex.
func (s *Session) clearLastTracesLocked() {
	for bankID, state := range s.lastTraces {
		clear(state.trace)
		delete(s.lastTraces, bankID)
	}
	if s.banking != nil {
		s.banking.Traces = nil
	}
}

// lastTraceListLocked returns the per-bank trace flags in bank-id order. The
// caller holds the session mutex.
func (s *Session) lastTraceListLocked() []banking.LastTrace {
	if len(s.lastTraces) == 0 {
		return []banking.LastTrace{}
	}
	traces := make([]banking.LastTrace, 0, len(s.lastTraces))
	for _, state := range s.lastTraces {
		traces = append(traces, banking.LastTrace{
			Kind:     state.kind,
			BankID:   state.bankID,
			HasTrace: len(state.trace) > 0,
		})
	}
	sort.Slice(traces, func(left, right int) bool {
		return traces[left].BankID < traces[right].BankID
	})
	return traces
}

// replaceLastTraceLocked replaces one bank's trace slot with an empty state and
// publishes the per-bank flags. The caller holds the session mutex.
func (s *Session) replaceLastTraceLocked(kind string, bankID model.BankConnectionID) {
	s.setLastTraceLocked(lastTraceState{kind: kind, bankID: bankID})
	if s.banking != nil {
		s.banking.Traces = s.lastTraceListLocked()
	}
}

// clearLastTraceLocked drops one bank's previous trace when a new sync starts.
// The caller holds the session mutex.
func (s *Session) clearLastTraceLocked(kind string, bankID model.BankConnectionID) {
	s.replaceLastTraceLocked(kind, bankID)
	s.clearConnectionTestHintsLocked()
}

// clearConnectionTestHintsLocked drops the last connection test's bank messages
// and strong-sync hint when a new sync starts. The caller holds the session
// mutex.
func (s *Session) clearConnectionTestHintsLocked() {
	if s.banking != nil && s.banking.ConnectionTest != nil {
		s.banking.ConnectionTest.Messages = nil
		s.banking.ConnectionTest.StrongSync = false
		s.banking.ConnectionTest.StrongSyncTAN = ""
	}
}

// SetConnectionTraceForTest installs one bank's in-memory trace. Tests only;
// production never calls it.
func (s *Session) SetConnectionTraceForTest(bankID int, trace []byte, blz, kind string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := model.BankConnectionID(bankID)
	s.setLastTraceLocked(lastTraceState{
		trace:  append([]byte(nil), trace...),
		blz:    blz,
		kind:   kind,
		bankID: id,
	})
	if s.banking != nil {
		s.banking.Traces = s.lastTraceListLocked()
	}
}

// connectionTestMessages copies the probe's bank messages into the banking
// state. The copy shares no slice with the outcome.
func connectionTestMessages(messages []connectiontest.BankMessage) []banking.BankMessage {
	if len(messages) == 0 {
		return nil
	}
	copied := make([]banking.BankMessage, len(messages))
	for index, message := range messages {
		copied[index] = banking.BankMessage{
			Code:    message.Code,
			Segment: message.Segment,
			Text:    message.Text,
		}
	}
	return copied
}

// setBankingErrorLocked publishes a localized banking error. The caller holds
// the session mutex.
func (s *Session) setBankingErrorLocked(key i18n.Key) {
	if s.banking == nil {
		return
	}
	message := i18n.Text(s.language, key)
	s.banking.Error = &message
}

// cancelledConnectionTestResult is the result a cancelled test leaves: no bank
// verdict, the cancelled reason, and the "other" kind. An offline session
// reuses it because it never starts a network test at all.
func cancelledConnectionTestResult(
	language i18n.Language,
	id model.BankConnectionID,
) *banking.ConnectionTestResult {
	cancelled := connectiontest.Outcome{
		Kind:      fintsprobe.NoGoOther,
		Other:     connectiontest.OtherCancelled,
		Cancelled: true,
	}
	return &banking.ConnectionTestResult{
		BankID:  id,
		Verdict: connectionTestVerdictFor(cancelled),
		Reason:  connectionTestReason(language, cancelled),
		Kind:    connectionTestKindName(fintsprobe.NoGoOther),
		Other:   connectiontest.OtherCancelled,
	}
}

// connectionTestVerdictFor is the tri-state the result carries: GO when the
// probe succeeded, NO-GO only when the test reached a bank verdict, and none
// when the unlock action stays unchanged because no bank verdict exists.
func connectionTestVerdictFor(outcome connectiontest.Outcome) string {
	if outcome.Go {
		return banking.ConnectionTestVerdictGo
	}
	if connectiontest.SyncUnlockActionFor(outcome) == connectiontest.SyncUnlockUnchanged {
		return banking.ConnectionTestVerdictNone
	}
	return banking.ConnectionTestVerdictNoGo
}

// applySyncUnlock stores or clears a bank's sync unlock after a completed
// connection test. The write runs as a profile-busy section, like other bank
// writes. A failure never changes the shown test result; the log line carries
// no bank data.
func applySyncUnlock(
	ctx context.Context,
	database *db.Database,
	service *banksync.BankingService,
	busy *accountsview.Busy,
	bankID model.BankConnectionID,
	blz,
	userID,
	serverURL string,
	today civil.Date,
	outcome connectiontest.Outcome,
) {
	action := connectiontest.SyncUnlockActionFor(outcome)
	if action == connectiontest.SyncUnlockUnchanged {
		return
	}
	var writeErr error
	run := func() {
		switch action {
		case connectiontest.SyncUnlockSet:
			writeErr = service.MarkSyncUnlocked(
				ctx,
				database,
				bankID,
				banksync.SyncFingerprint(blz, userID, serverURL),
				today,
			)
		case connectiontest.SyncUnlockClear:
			writeErr = service.MarkSyncLocked(ctx, database, bankID)
		}
	}
	if busy != nil {
		busy.Run(run)
	} else {
		run()
	}
	if writeErr != nil {
		slog.Default().Error("banking: could not update the sync unlock state")
	}
}

// connectionTestReason localizes an outcome. It never includes bank text.
func connectionTestReason(language i18n.Language, outcome connectiontest.Outcome) string {
	if outcome.Cancelled || outcome.Other == connectiontest.OtherCancelled {
		return i18n.Text(language, i18n.TestConnectionCancelled)
	}
	if outcome.Go {
		return i18n.Text(language, i18n.TestConnectionGo)
	}
	// A 9078 after the login says the bank has not received the product
	// registration yet. Say so instead of showing the generic bank-error line.
	if outcome.Kind == fintsprobe.NoGoOther && outcome.Other == "BankError" &&
		connectionTestHasCode(outcome.Codes, "9078") {
		return i18n.Text(language, i18n.TestConnectionRegistrationMissing)
	}
	// The probe reduces a locked account and a rejected PIN to the same kind,
	// so the lock code is what tells them apart here.
	if outcome.Other == "AccountLocked" ||
		(outcome.Kind == fintsprobe.NoGoLoginRejected && connectionTestHasCode(outcome.Codes, "3938")) {
		return i18n.Text(language, i18n.TestConnectionAccountLocked)
	}
	switch outcome.Other {
	case "PinRejected":
		return i18n.Text(language, i18n.TestConnectionLoginRejected)
	case "TanRejected":
		return i18n.Text(language, i18n.TestConnectionTanRejected)
	case "BankError":
		return i18n.Text(language, i18n.TestConnectionBankError)
	case "Protocol":
		return i18n.Text(language, i18n.TestConnectionProtocol)
	case "NoAccounts":
		return i18n.Text(language, i18n.TestConnectionNoAccounts)
	case "BalanceAbsent":
		return i18n.Text(language, i18n.TestConnectionBalanceAbsent)
	case "Transport":
		return i18n.Text(language, i18n.TestConnectionTransport)
	case "PollLimit", "TouchdownLimit":
		return i18n.Text(language, i18n.TestConnectionApprovalTimedOut)
	case connectiontest.OtherInvalidLogin:
		return i18n.Text(language, i18n.TestConnectionInvalidLogin)
	case connectiontest.OtherProductIDMissing, connectiontest.OtherProductIDInvalid:
		return i18n.Text(language, i18n.TestConnectionProductID)
	}
	switch outcome.Kind {
	case fintsprobe.NoGoLoginRejected:
		return i18n.Text(language, i18n.TestConnectionLoginRejected)
	case fintsprobe.NoGoTanMethodUnsupported:
		return i18n.Text(language, i18n.TestConnectionTanMethodUnsupported)
	case fintsprobe.NoGoTanTimeout:
		return i18n.Text(language, i18n.TestConnectionTanTimeout)
	case fintsprobe.NoGoStatementsUnavailable:
		return i18n.Text(language, i18n.TestConnectionStatementsUnavailable)
	}
	return i18n.Text(language, i18n.TestConnectionUnexpected)
}

// connectionTestKindName is the stable result name for a NO-GO kind.
func connectionTestKindName(kind fintsprobe.NoGoKind) string {
	switch kind {
	case fintsprobe.NoGoLoginRejected:
		return banking.ConnectionTestKindLoginRejected
	case fintsprobe.NoGoTanMethodUnsupported:
		return banking.ConnectionTestKindTanMethodUnsupported
	case fintsprobe.NoGoTanTimeout:
		return banking.ConnectionTestKindTanTimeout
	case fintsprobe.NoGoStatementsUnavailable:
		return banking.ConnectionTestKindStatementsUnavailable
	default:
		return banking.ConnectionTestKindOther
	}
}

// connectionTestHasCode reports whether codes contains code.
func connectionTestHasCode(codes []string, code string) bool {
	for _, candidate := range codes {
		if candidate == code {
			return true
		}
	}
	return false
}

// connectionTraceFileName builds the dialog's default name.
func connectionTraceFileName(blz string, now time.Time) string {
	return "finglass-trace-" + blz + "-" + now.Format("20060102-1504") + ".txt"
}

// writeConnectionTrace creates the file with 0600, truncates an existing file
// and forces its mode to 0600 before writing.
func writeConnectionTrace(path string, trace []byte) error {
	// #nosec G304 -- the path comes only from the user's save dialog.
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	if err := privatefs.SecureFile(path); err != nil && !privatefs.Unsupported(err) {
		return err
	}
	_, err = file.Write(trace)
	return err
}

// BankingRemoveBank deletes an online bank with its remembered PIN and
// registration, as banking::delete_bank does.
func (s *Session) BankingRemoveBank(bankID int) {
	s.mu.Lock()
	if s.refuseBankingIfSyncingLocked() {
		s.mu.Unlock()
		s.notifyBanking()
		return
	}
	job := s.beginDeleteOnlineBankLocked(bankID)
	s.mu.Unlock()
	s.startBankingJob(job)
}

// beginDeleteOnlineBankLocked prepares banking::delete_bank. The caller holds
// the session mutex.
func (s *Session) beginDeleteOnlineBankLocked(bankID int) *bankingJob {
	id := model.BankConnectionID(bankID)
	busy := s.profileBusy
	job := s.beginBankingActionLocked(func(
		ctx context.Context,
		database *db.Database,
		service *banksync.BankingService,
		state *banking.BankingState,
	) {
		_ = state.RemoveBank(ctx, database, service, &busy, id)
	})
	if job != nil {
		job.removeTrace = true
		job.removeTraceBankID = id
	}
	return job
}

// BankingClearMessages clears the bank-login error and success banner.
func (s *Session) BankingClearMessages() {
	s.mu.Lock()
	if s.banking != nil {
		s.banking.ClearMessages()
	}
	s.mu.Unlock()
	s.notifyBanking()
}

// BankingOpenConnectionDialog opens the connection-settings dialog.
func (s *Session) BankingOpenConnectionDialog(bankID int) {
	s.mu.Lock()
	if s.refuseBankingIfSyncingLocked() {
		s.mu.Unlock()
		s.notifyBanking()
		return
	}
	bank := s.bankingBankLocked(bankID)
	if bank == nil || s.banking == nil {
		s.mu.Unlock()
		return
	}
	pinText := ""
	if bank.Offline {
		pinText = ""
	} else if bank.HasSavedPin {
		pinText = i18n.Text(s.language, i18n.PinSavedForSyncs)
	} else if s.banking.CanRememberPin {
		pinText = i18n.Text(s.language, i18n.PinAskedEverySync)
	} else {
		pinText = i18n.Text(s.language, i18n.PinNeverStored)
	}
	title := i18n.Text(s.language, i18n.RenameConnection)
	if !bank.Offline {
		title = i18n.Format(s.language, i18n.OnlineBankingFor, i18n.Str(bank.BankName))
	}
	serverURL := ""
	if bank.ServerURL != nil {
		serverURL = *bank.ServerURL
	}
	syncing := s.banking.SyncingBank != nil && *s.banking.SyncingBank == bank.ID
	s.accountsDialog = AccountsDialogState{
		Kind:                     "connection",
		Title:                    title,
		AccountName:              bank.BankName,
		BankID:                   bankID,
		Offline:                  bank.Offline,
		ConnectionName:           bank.BankName,
		ConnectionBLZ:            bank.BLZ,
		ConnectionUserID:         bank.UserID,
		ConnectionServerURL:      serverURL,
		ConnectionHasPin:         bank.HasSavedPin,
		ConnectionPinText:        pinText,
		ConnectionPinForgetAfter: bank.PinForgetAfter,
		ConnectionSyncing:        syncing,
	}
	s.mu.Unlock()
	s.notifyBankingAndAccounts()
}

// BankingOpenHistoryDialog opens the history-from dialog with the stored date or
// FinDesk's 90-day default.
func (s *Session) BankingOpenHistoryDialog(bankID int) {
	s.mu.Lock()
	if s.refuseBankingIfSyncingLocked() {
		s.mu.Unlock()
		s.notifyBanking()
		return
	}
	bank := s.bankingBankLocked(bankID)
	if bank == nil {
		s.mu.Unlock()
		return
	}
	today := s.today()
	start := today.AddDays(-banksync.InitialSyncDays)
	if bank.SyncFrom != nil {
		start = *bank.SyncFrom
	}
	s.accountsDialog = AccountsDialogState{
		Kind:            "history",
		Title:           i18n.Format(s.language, i18n.FetchHistoryFor, i18n.Str(bank.BankName)),
		BankID:          bankID,
		HistoryDate:     format.Date(start),
		HistoryHasStart: bank.SyncFrom != nil,
	}
	s.mu.Unlock()
	s.notifyBankingAndAccounts()
}

// bankingBankLocked finds one bank in the banking state. The caller holds the
// session mutex.
func (s *Session) bankingBankLocked(bankID int) *banking.BankItem {
	if s.banking == nil {
		return nil
	}
	for index := range s.banking.Banks {
		if int64(s.banking.Banks[index].ID) == int64(bankID) {
			return &s.banking.Banks[index]
		}
	}
	return nil
}

// BankingHandleMenu handles one entry of a bank card's menu, as
// banking::handle_bank_menu does.
func (s *Session) BankingHandleMenu(bankID int, action string) {
	switch action {
	case "sync":
		s.BankingStartSync(bankID)
	case "test-connection":
		s.BankingTestConnection(bankID)
	case "history":
		s.BankingOpenHistoryDialog(bankID)
	case "clear-history":
		s.BankingClearHistory(bankID)
	case "include":
		s.BankingSetIncludeInSyncAll(bankID)
	case "rename", "connection":
		s.BankingOpenConnectionDialog(bankID)
	case "forget-pin":
		s.BankingForgetPin(bankID)
	case "delete":
		s.mu.Lock()
		s.AccountsOpenDeleteBankLocked(bankID)
		s.mu.Unlock()
		s.notifyBankingAndAccounts()
	}
}

// AccountsOpenDeleteBankLocked opens the delete-bank confirmation while the
// caller holds the session mutex.
func (s *Session) AccountsOpenDeleteBankLocked(bankID int) {
	bank := s.accountsBankLocked(bankID)
	if bank == nil {
		return
	}
	s.accounts.ClearMessages()
	s.accountsDialog = AccountsDialogState{
		Kind:   "delete-bank",
		Title:  i18n.Format(s.language, i18n.RemoveBankTitle, i18n.Str(bank.BankName)),
		Text:   i18n.Text(s.language, i18n.RemoveBankText),
		BankID: bankID,
	}
}

func cloneStringPointer(value *string) *string {
	if value == nil {
		return nil
	}
	copied := *value
	return &copied
}

func cloneCivilDate(value *civil.Date) *civil.Date {
	if value == nil {
		return nil
	}
	copied := *value
	return &copied
}

func cloneTimePointer(value *time.Time) *time.Time {
	if value == nil {
		return nil
	}
	copied := *value
	return &copied
}
