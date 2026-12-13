// Package findeskimport imports a FinDesk profile into a Finglass profile.
//
// An empty target takes the full import: ids are kept and seeded categories are
// replaced. A target that already holds data takes the incremental import: only
// what Finglass does not have yet is added, and no existing Finglass row is
// updated or deleted.
//
// The import copies the FinDesk database into a private temporary folder first
// and opens that copy read-write. It never writes to the selected FinDesk
// folder. All target inserts run in one transaction with one audit entry;
// copied document files are removed again when the transaction fails.
//
// FinDesk's payment orders are never imported. The only access to that table is
// a row count for the report.
package findeskimport

import (
	"errors"
	"strings"
	"time"

	"github.com/MaMissaoui/Finglass/internal/core/db"
	"github.com/MaMissaoui/Finglass/internal/core/i18n"
	"github.com/MaMissaoui/Finglass/internal/core/secret"
)

// ImportCounts says how many rows of one source table were imported or
// skipped.
type ImportCounts struct {
	// Imported is the number of rows inserted into the target.
	Imported int
	// Present is the number of rows that matched existing Finglass data and
	// were left alone (incremental imports only).
	Present int
	// Skipped is the number of rows skipped for any reason.
	Skipped int
	// SkippedOrphan is the number of rows skipped because a referenced
	// account, category or document does not exist.
	SkippedOrphan int
	// SkippedInvalid is the number of rows skipped because a value is missing
	// or fails a Finglass rule.
	SkippedInvalid int
	// SkippedFractionalAmount is the number of rows skipped because a
	// monetary value is not whole at the currency's exponent.
	SkippedFractionalAmount int
}

func (c *ImportCounts) recordImport() {
	c.Imported++
}

func (c *ImportCounts) recordPresent() {
	c.Present++
}

func (c *ImportCounts) recordOrphan() {
	c.Skipped++
	c.SkippedOrphan++
}

func (c *ImportCounts) recordInvalid() {
	c.Skipped++
	c.SkippedInvalid++
}

func (c *ImportCounts) recordFractional() {
	c.Skipped++
	c.SkippedFractionalAmount++
}

// DocumentImportCounts says how many documents were copied, and why the others
// were left behind.
type DocumentImportCounts struct {
	// Copied is the number of documents whose file was copied and whose row
	// was inserted.
	Copied int
	// Present is the number of documents that matched existing Finglass data
	// and were left alone, file uncopied (incremental imports only).
	Present int
	// Skipped is the number of documents skipped for any reason.
	Skipped int
	// Missing is the number of documents whose file was not found inside the
	// FinDesk documents folder.
	Missing int
	// Refused is the number of documents whose file is larger than
	// limits.MaxDocumentBytes.
	Refused int
	// SkippedInvalid is the number of documents skipped because their row
	// could not be converted.
	SkippedInvalid int
}

func (c *DocumentImportCounts) recordPresent() {
	c.Present++
}

// SettingsImportCounts says how many settings were imported or dropped by the
// allow-list.
type SettingsImportCounts struct {
	// Imported is the number of settings written to the target.
	Imported int
	// Present is the number of settings whose key already exists in the
	// target and was left alone (incremental imports only).
	Present int
	// Skipped is the number of settings dropped because they are not on the
	// allow-list.
	Skipped int
}

func (c *SettingsImportCounts) recordPresent() {
	c.Present++
}

// ServerURLLookup returns the FinTS server URL for a bank code (BLZ).
type ServerURLLookup func(blz string) (string, bool)

// FinDeskImportReport is what one FinDesk import did, as counts only.
type FinDeskImportReport struct {
	// Incremental says whether the incremental path ran, adding only what
	// Finglass did not have yet.
	Incremental bool
	// AccountGroups counts account groups.
	AccountGroups ImportCounts
	// BankConnections counts bank connections (login state and capabilities
	// are not copied).
	BankConnections ImportCounts
	// Accounts counts accounts.
	Accounts ImportCounts
	// Categories counts categories (a full import replaces existing Finglass
	// categories, an incremental import keeps them).
	Categories ImportCounts
	// Rules counts rules.
	Rules ImportCounts
	// Transactions counts transactions.
	Transactions ImportCounts
	// TransactionsMatchedByDateAndAmount counts transactions the hash pass
	// would have inserted but that matched an existing Finglass booking of
	// the same account, booking date and amount anyway (incremental imports
	// only). They are also part of Transactions.Present.
	TransactionsMatchedByDateAndAmount int
	// DeletedBookings counts deleted bookings remembered for duplicate
	// detection.
	DeletedBookings ImportCounts
	// PendingBookings counts pending bookings.
	PendingBookings ImportCounts
	// Documents counts documents and their files.
	Documents DocumentImportCounts
	// OCRTexts counts OCR texts.
	OCRTexts ImportCounts
	// Settings counts settings kept by the allow-list.
	Settings SettingsImportCounts
	// PaymentOrdersLeftBehind counts FinDesk payment orders that were
	// deliberately left behind.
	PaymentOrdersLeftBehind int
	// ServerURLsFilled counts imported bank connections whose empty server URL
	// was filled from FinDesk's bank list.
	ServerURLsFilled int
	// BankConnectionsWithoutServerURL counts imported, online bank connections
	// that still have no server URL.
	BankConnectionsWithoutServerURL int
}

// TotalSkipped returns rows skipped across all imported tables, documents and
// settings.
func (r FinDeskImportReport) TotalSkipped() int {
	return r.AccountGroups.Skipped +
		r.BankConnections.Skipped +
		r.Accounts.Skipped +
		r.Categories.Skipped +
		r.Rules.Skipped +
		r.Transactions.Skipped +
		r.DeletedBookings.Skipped +
		r.PendingBookings.Skipped +
		r.Documents.Skipped +
		r.OCRTexts.Skipped +
		r.Settings.Skipped
}

// TotalPresent returns rows that matched existing Finglass data and were left
// alone, across all imported tables, documents and settings.
func (r FinDeskImportReport) TotalPresent() int {
	return r.AccountGroups.Present +
		r.BankConnections.Present +
		r.Accounts.Present +
		r.Categories.Present +
		r.Rules.Present +
		r.Transactions.Present +
		r.DeletedBookings.Present +
		r.PendingBookings.Present +
		r.Documents.Present +
		r.OCRTexts.Present +
		r.Settings.Present
}

// Summary returns a user-visible summary in language: one line per non-zero
// count, one present line when rows matched existing data, or one "nothing"
// line, followed by the server-URL lines.
func (r FinDeskImportReport) Summary(language i18n.Language) string {
	counts := []struct {
		key   i18n.Key
		count int
	}{
		{i18n.FinDeskImportCountAccountGroups, r.AccountGroups.Imported},
		{i18n.FinDeskImportCountBankConnections, r.BankConnections.Imported},
		{i18n.FinDeskImportCountAccounts, r.Accounts.Imported},
		{i18n.FinDeskImportCountCategories, r.Categories.Imported},
		{i18n.FinDeskImportCountRules, r.Rules.Imported},
		{i18n.FinDeskImportCountTransactions, r.Transactions.Imported},
		{i18n.FinDeskImportCountDeletedBookings, r.DeletedBookings.Imported},
		{i18n.FinDeskImportCountPendingBookings, r.PendingBookings.Imported},
		{i18n.FinDeskImportCountDocuments, r.Documents.Copied},
		{i18n.FinDeskImportCountOCRTexts, r.OCRTexts.Imported},
		{i18n.FinDeskImportCountSettings, r.Settings.Imported},
		{i18n.FinDeskImportCountSkipped, r.TotalSkipped()},
		{i18n.FinDeskImportCountMissingFiles, r.Documents.Missing},
		{i18n.FinDeskImportCountRefusedDocuments, r.Documents.Refused},
		{i18n.FinDeskImportCountLeftBehindOrders, r.PaymentOrdersLeftBehind},
	}

	lines := make([]string, 0, len(counts)+3)
	for _, count := range counts {
		if count.count == 0 {
			continue
		}
		lines = append(lines, i18n.Format(
			language,
			count.key,
			i18n.Int(int64(count.count)),
		))
	}
	present := r.TotalPresent()
	if len(lines) == 0 {
		if present > 0 {
			lines = append(lines, i18n.Text(language, i18n.FinDeskImportNothingNew))
		} else {
			lines = append(lines, i18n.Text(language, i18n.FinDeskImportNothing))
		}
	}
	if present > 0 {
		lines = append(lines, i18n.Format(
			language,
			i18n.FinDeskImportCountPresent,
			i18n.Int(int64(present)),
		))
	}
	if r.ServerURLsFilled > 0 {
		lines = append(lines, i18n.Format(
			language,
			i18n.FinDeskImportServerURLsFilled,
			i18n.Int(int64(r.ServerURLsFilled)),
		))
	}
	if r.BankConnectionsWithoutServerURL > 0 {
		lines = append(lines, i18n.Format(
			language,
			i18n.FinDeskImportServerURLsMissing,
			i18n.Int(int64(r.BankConnectionsWithoutServerURL)),
		))
	}
	return strings.Join(lines, "\n")
}

// ErrorKind identifies a FinDesk import failure.
type ErrorKind int

const (
	// KindNotFound means no findesk.db exists in the selected folder.
	KindNotFound ErrorKind = iota
	// KindWrongPassphrase means the FinDesk passphrase does not open the
	// database.
	KindWrongPassphrase
	// KindNotFinDesk means the database does not hold FinDesk's tables.
	KindNotFinDesk
	// KindSourceChanged means the FinDesk files changed while they were
	// copied; FinDesk is probably still running.
	KindSourceChanged
	// KindDatabase means a database operation failed.
	KindDatabase
	// KindIO means a file operation failed.
	KindIO
)

// FinDeskImportError is everything that can go wrong while importing a FinDesk
// profile. Database and file errors are wrapped transparently, so errors.Is and
// errors.As see the cause.
type FinDeskImportError struct {
	// Kind says which failure this is.
	Kind ErrorKind
	// Err is the underlying database or file error, for KindDatabase and
	// KindIO.
	Err error
}

// The sentinel errors for the user-visible failures. Use errors.Is.
var (
	// ErrNotFound means no findesk.db exists in the selected folder.
	ErrNotFound = &FinDeskImportError{Kind: KindNotFound}
	// ErrWrongPassphrase means the FinDesk passphrase does not open the
	// database.
	ErrWrongPassphrase = &FinDeskImportError{Kind: KindWrongPassphrase}
	// ErrNotFinDesk means the database does not hold FinDesk's tables.
	ErrNotFinDesk = &FinDeskImportError{Kind: KindNotFinDesk}
	// ErrSourceChanged means the FinDesk files changed while they were copied.
	ErrSourceChanged = &FinDeskImportError{Kind: KindSourceChanged}
)

// Error returns the English text, or the wrapped technical error's text.
func (e *FinDeskImportError) Error() string {
	return e.Message(i18n.En)
}

// Unwrap returns the underlying database or file error.
func (e *FinDeskImportError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// Is reports whether target is a FinDesk import error of the same kind.
func (e *FinDeskImportError) Is(target error) bool {
	if e == nil {
		return false
	}
	other, ok := target.(*FinDeskImportError)
	if !ok {
		return false
	}
	return e.Kind == other.Kind
}

// Message returns the user text in language. Technical failures keep their
// English description.
func (e *FinDeskImportError) Message(language i18n.Language) string {
	if e == nil {
		return ""
	}
	switch e.Kind {
	case KindNotFound:
		return i18n.Format(language, i18n.ErrorFinDeskNotFound)
	case KindWrongPassphrase:
		return i18n.Format(language, i18n.ErrorFinDeskWrongPassphrase)
	case KindNotFinDesk:
		return i18n.Format(language, i18n.ErrorFinDeskNotFinDesk)
	case KindSourceChanged:
		return i18n.Format(language, i18n.ErrorFinDeskSourceChanged)
	default:
		if e.Err != nil {
			return e.Err.Error()
		}
		return ""
	}
}

func newDatabaseError(err error) *FinDeskImportError {
	return &FinDeskImportError{Kind: KindDatabase, Err: err}
}

func newIOError(err error) *FinDeskImportError {
	return &FinDeskImportError{Kind: KindIO, Err: err}
}

func asImportError(err error) error {
	if err == nil {
		return nil
	}
	var importError *FinDeskImportError
	if errors.As(err, &importError) {
		return importError
	}
	return newDatabaseError(err)
}

// VerifyPassphrase checks that passphrase opens the FinDesk database in
// findeskDataDir.
//
// This is the import's own copy-and-open, so nothing is written to the FinDesk
// folder; the copy is dropped again.
func VerifyPassphrase(dataDir string, passphrase *secret.Passphrase) error {
	source, err := openSource(dataDir, passphrase)
	if err != nil {
		return err
	}
	_ = source.Close()
	return nil
}

// Import imports a FinDesk profile into a Finglass profile database. An empty
// target takes the full import (ids kept, seeded categories replaced); a
// target that already holds data takes the incremental import, which only adds
// what Finglass does not have yet.
//
// targetDocumentsDir is `<Finglass profile>/documents`; findeskDataDir is the
// folder holding FinDesk's findesk.db and documents/. offset is used for
// FinDesk's zone-less dates and datetimes.
func Import(
	target *db.Database,
	targetDocumentsDir string,
	findeskDataDir string,
	passphrase *secret.Passphrase,
	offset *time.Location,
	lookup ServerURLLookup,
) (*FinDeskImportReport, error) {
	if offset == nil {
		offset = time.UTC
	}
	return run(target, targetDocumentsDir, findeskDataDir, passphrase, offset, lookup)
}
