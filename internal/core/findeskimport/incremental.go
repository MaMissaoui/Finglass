// The incremental path of the FinDesk import: the target already holds data.
//
// Only what Finglass does not have yet is added. No existing Finglass row is
// updated or deleted, FinDesk ids are never written (SQLite assigns ids), and
// every foreign key goes through a FinDesk-id → Finglass-id map. A row that
// matches existing Finglass data is counted as present and left alone:
// transactions match by import hash first and, because Finglass's own sync
// can build a different hash for the same real booking, by account, booking
// date and amount second.
package findeskimport

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/MaMissaoui/Finglass/internal/app/prefs"
	"github.com/MaMissaoui/Finglass/internal/core/money"
	"github.com/MaMissaoui/Finglass/internal/core/repo"
)

// importIncremental adds the FinDesk rows the target does not have yet.
func importIncremental(
	ctx context.Context,
	transaction *sql.Tx,
	report *FinDeskImportReport,
	data *sourceData,
	findeskDataDir string,
	targetDocumentsDir string,
	offset *time.Location,
	lookup ServerURLLookup,
	copies *copiedFiles,
) error {
	primaryCurrency := primaryCurrency(data.settings)

	groupIDs, err := incrementalAccountGroups(ctx, transaction, report, data.accountGroups)
	if err != nil {
		return err
	}

	bankIDs, err := incrementalBankConnections(ctx, transaction, report, data.bankAccess, offset, lookup)
	if err != nil {
		return err
	}

	accountIDs, insertedAccounts, err := incrementalAccounts(
		ctx,
		transaction,
		report,
		data.accounts,
		bankIDs,
		groupIDs,
		offset,
	)
	if err != nil {
		return err
	}

	categoryIDs, err := incrementalCategories(
		ctx,
		transaction,
		report,
		data.categories,
		primaryCurrency,
	)
	if err != nil {
		return err
	}

	if err := incrementalRules(ctx, transaction, report, data.rules, categoryIDs); err != nil {
		return err
	}

	deletedBookings, err := existingDeletedBookings(ctx, transaction)
	if err != nil {
		return err
	}

	transactionIDs, err := incrementalTransactions(
		ctx,
		transaction,
		report,
		data.transactions,
		accountIDs,
		categoryIDs,
		insertedAccounts,
		deletedBookings,
		offset,
	)
	if err != nil {
		return err
	}

	if err := incrementalDeletedBookings(
		ctx,
		transaction,
		report,
		data.deletedBookings,
		accountIDs,
		deletedBookings,
		offset,
	); err != nil {
		return err
	}

	if err := incrementalPendingBookings(
		ctx,
		transaction,
		report,
		data.pendingBookings,
		accountIDs,
		insertedAccounts,
		offset,
	); err != nil {
		return err
	}

	documentIDs, copiedDocuments, err := incrementalDocuments(
		ctx,
		transaction,
		report,
		data.documents,
		transactionIDs,
		findeskDataDir,
		targetDocumentsDir,
		offset,
		copies,
	)
	if err != nil {
		return err
	}

	if err := incrementalOCRTexts(
		ctx,
		transaction,
		report,
		data.ocrTexts,
		documentIDs,
		copiedDocuments,
	); err != nil {
		return err
	}

	return incrementalSettings(ctx, transaction, report, data.settings)
}

// mappedID maps a FinDesk id through ids, or nil when the row was neither
// imported nor matched.
func mappedID(id *int64, ids map[int64]int64) *int64 {
	if id == nil {
		return nil
	}
	mapped, present := ids[*id]
	if !present {
		return nil
	}
	return &mapped
}

// textValue returns a stored text column, or "" when it is NULL.
func textValue(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

// insertReturningID inserts one row and returns the id SQLite assigned.
func insertReturningID(ctx context.Context, transaction *sql.Tx, statement string, args ...any) (int64, error) {
	result, err := transaction.ExecContext(ctx, statement, args...)
	if err != nil {
		return 0, newDatabaseError(err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		return 0, newDatabaseError(err)
	}
	return id, nil
}

type existingGroup struct {
	id   int64
	name *string
}

// incrementalAccountGroups maps groups that already exist (same trimmed name)
// and inserts the rest.
func incrementalAccountGroups(
	ctx context.Context,
	transaction *sql.Tx,
	report *FinDeskImportReport,
	rows []accountGroupRow,
) (map[int64]int64, error) {
	existing, err := queryAll(ctx, transaction,
		"SELECT id, name FROM account_groups ORDER BY id",
		func(values []any) (existingGroup, error) {
			return existingGroup{id: mustInt64(values[0]), name: mustOptionalString(values[1])}, nil
		},
	)
	if err != nil {
		return nil, err
	}
	byName := make(map[string]int64, len(existing))
	for _, row := range existing {
		if row.name == nil {
			continue
		}
		key := strings.TrimSpace(*row.name)
		if _, present := byName[key]; !present {
			byName[key] = row.id
		}
	}

	ids := make(map[int64]int64, len(rows))
	for _, row := range rows {
		if row.name == nil || row.sortOrder == nil {
			report.AccountGroups.recordInvalid()
			continue
		}
		if id, present := byName[strings.TrimSpace(*row.name)]; present {
			ids[row.id] = id
			report.AccountGroups.recordPresent()
			continue
		}
		id, err := insertReturningID(
			ctx,
			transaction,
			"INSERT INTO account_groups (name, sort_order) VALUES (?1, ?2)",
			*row.name,
			*row.sortOrder,
		)
		if err != nil {
			return nil, err
		}
		ids[row.id] = id
		report.AccountGroups.recordImport()
	}
	return ids, nil
}

type existingBank struct {
	id     int64
	blz    *string
	userID *string
}

// incrementalBankConnections maps connections that already exist (same trimmed
// blz and user id) without touching them, and inserts the rest with the
// server-URL lookup of the full path.
func incrementalBankConnections(
	ctx context.Context,
	transaction *sql.Tx,
	report *FinDeskImportReport,
	rows []bankAccessRow,
	offset *time.Location,
	lookup ServerURLLookup,
) (map[int64]int64, error) {
	existing, err := queryAll(ctx, transaction,
		"SELECT id, blz, user_id FROM bank_connections ORDER BY id",
		func(values []any) (existingBank, error) {
			return existingBank{
				id:     mustInt64(values[0]),
				blz:    mustOptionalString(values[1]),
				userID: mustOptionalString(values[2]),
			}, nil
		},
	)
	if err != nil {
		return nil, err
	}
	byLogin := make(map[string]int64, len(existing))
	for _, row := range existing {
		if row.blz == nil || row.userID == nil {
			continue
		}
		key := bankLoginKey(*row.blz, *row.userID)
		if _, present := byLogin[key]; !present {
			byLogin[key] = row.id
		}
	}

	ids := make(map[int64]int64, len(rows))
	for _, row := range rows {
		values, err := bankValuesFrom(row, offset)
		if err != nil {
			report.BankConnections.recordInvalid()
			continue
		}
		if id, present := byLogin[bankLoginKey(values.blz, values.userID)]; present {
			ids[row.id] = id
			report.BankConnections.recordPresent()
			continue
		}
		if values.serverURL == nil || strings.TrimSpace(*values.serverURL) == "" {
			if lookup != nil {
				if filled, ok := lookup(strings.TrimSpace(values.blz)); ok && strings.TrimSpace(filled) != "" {
					values.serverURL = &filled
					report.ServerURLsFilled++
				}
			}
		}
		if !values.offline && (values.serverURL == nil || strings.TrimSpace(*values.serverURL) == "") {
			report.BankConnectionsWithoutServerURL++
		}
		id, err := insertReturningID(
			ctx,
			transaction,
			`INSERT INTO bank_connections (
			    bank_name, blz, bic, user_id, server_url, tan_method, sync_from, last_sync,
			    capabilities, include_in_sync_all, offline
			 ) VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, NULL, ?9, ?10)`,
			values.bankName,
			values.blz,
			values.bic,
			values.userID,
			values.serverURL,
			values.tanMethod,
			values.syncFrom,
			values.lastSync,
			repo.ToIntBool(values.includeInSyncAll),
			repo.ToIntBool(values.offline),
		)
		if err != nil {
			return nil, err
		}
		ids[row.id] = id
		report.BankConnections.recordImport()
	}
	return ids, nil
}

func bankLoginKey(blz, userID string) string {
	return strings.TrimSpace(blz) + "\x00" + strings.TrimSpace(userID)
}

type existingAccount struct {
	id               int64
	bankConnectionID *int64
	iban             *string
	accountNumber    *string
	currency         string
}

// incrementalAccounts maps accounts that already exist and inserts the rest
// with their mapped bank connection and group.
//
// A FinDesk account matches an existing row when both have an IBAN and they
// are equal without spaces and case, or else when both hang on the same mapped
// bank connection, carry the same non-empty account number and the same
// currency.
func incrementalAccounts(
	ctx context.Context,
	transaction *sql.Tx,
	report *FinDeskImportReport,
	rows []accountRow,
	bankIDs map[int64]int64,
	groupIDs map[int64]int64,
	offset *time.Location,
) (map[int64]int64, map[int64]struct{}, error) {
	existing, err := queryAll(ctx, transaction,
		`SELECT id, bank_connection_id, iban, account_number, currency
		 FROM accounts ORDER BY id`,
		func(values []any) (existingAccount, error) {
			return existingAccount{
				id:               mustInt64(values[0]),
				bankConnectionID: mustOptionalInt64(values[1]),
				iban:             mustOptionalString(values[2]),
				accountNumber:    mustOptionalString(values[3]),
				currency:         textValue(mustOptionalString(values[4])),
			}, nil
		},
	)
	if err != nil {
		return nil, nil, err
	}

	ids := make(map[int64]int64, len(rows))
	inserted := make(map[int64]struct{})
	for _, row := range rows {
		values, err := accountValuesFrom(row, offset)
		if err != nil {
			report.Accounts.recordInvalid()
			continue
		}

		bankConnectionID := mappedID(values.bankConnectionID, bankIDs)
		if match, ok := matchAccount(existing, values, bankConnectionID); ok {
			ids[row.id] = match
			report.Accounts.recordPresent()
			continue
		}

		id, err := insertReturningID(
			ctx,
			transaction,
			`INSERT INTO accounts (
			    bank_connection_id, institution, name, iban, account_number, currency, account_type,
			    balance_minor, balance_updated_at, group_id
			 ) VALUES (?1, NULL, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9)`,
			bankConnectionID,
			values.name,
			values.iban,
			values.accountNumber,
			values.currency.String(),
			values.accountType.AsStr(),
			values.balanceMinor,
			values.balanceUpdatedAt,
			mappedID(values.groupID, groupIDs),
		)
		if err != nil {
			return nil, nil, err
		}
		ids[row.id] = id
		inserted[row.id] = struct{}{}
		report.Accounts.recordImport()
	}
	return ids, inserted, nil
}

// matchAccount returns the first existing row (in id order) that matches the
// converted FinDesk account.
func matchAccount(existing []existingAccount, values accountValues, bankConnectionID *int64) (int64, bool) {
	for _, row := range existing {
		if accountRowsMatch(row, values, bankConnectionID) {
			return row.id, true
		}
	}
	return 0, false
}

func accountRowsMatch(existing existingAccount, values accountValues, bankConnectionID *int64) bool {
	left := normalizedIBAN(values.iban)
	right := normalizedIBAN(existing.iban)
	if left != nil && right != nil {
		return *left == *right
	}
	if bankConnectionID == nil || existing.bankConnectionID == nil {
		return false
	}
	if *bankConnectionID != *existing.bankConnectionID {
		return false
	}
	number := trimmedNonEmpty(values.accountNumber)
	if number == "" || number != trimmedNonEmpty(existing.accountNumber) {
		return false
	}
	return values.currency.String() == existing.currency
}

// normalizedIBAN removes the spaces and upper-cases an IBAN, or returns nil
// when it is absent or blank.
func normalizedIBAN(value *string) *string {
	if value == nil {
		return nil
	}
	trimmed := strings.TrimSpace(*value)
	if trimmed == "" {
		return nil
	}
	normalized := strings.ToUpper(strings.ReplaceAll(trimmed, " ", ""))
	return &normalized
}

func trimmedNonEmpty(value *string) string {
	if value == nil {
		return ""
	}
	return strings.TrimSpace(*value)
}

type existingCategory struct {
	id   int64
	name *string
}

// incrementalCategories maps categories that already exist (same trimmed name,
// case-insensitive) and inserts the rest.
func incrementalCategories(
	ctx context.Context,
	transaction *sql.Tx,
	report *FinDeskImportReport,
	rows []categoryRow,
	currency money.Currency,
) (map[int64]int64, error) {
	existing, err := queryAll(ctx, transaction,
		"SELECT id, name FROM categories ORDER BY id",
		func(values []any) (existingCategory, error) {
			return existingCategory{id: mustInt64(values[0]), name: mustOptionalString(values[1])}, nil
		},
	)
	if err != nil {
		return nil, err
	}
	byName := make(map[string]int64, len(existing))
	for _, row := range existing {
		if row.name == nil {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(*row.name))
		if _, present := byName[key]; !present {
			byName[key] = row.id
		}
	}

	ids := make(map[int64]int64, len(rows))
	for _, row := range rows {
		values, err := categoryValuesFrom(row, currency)
		if err != nil {
			if errors.Is(err, errFractionalAmount) {
				report.Categories.recordFractional()
			} else {
				report.Categories.recordInvalid()
			}
			continue
		}
		if id, present := byName[strings.ToLower(strings.TrimSpace(values.name))]; present {
			ids[row.id] = id
			report.Categories.recordPresent()
			continue
		}
		id, err := insertReturningID(
			ctx,
			transaction,
			`INSERT INTO categories (
			    name, color, budget_limit_minor, is_tax_relevant, is_transfer
			 ) VALUES (?1, ?2, ?3, ?4, ?5)`,
			values.name,
			values.color,
			values.budgetLimitMinor,
			repo.ToIntBool(values.isTaxRelevant),
			repo.ToIntBool(values.isTransfer),
		)
		if err != nil {
			return nil, err
		}
		ids[row.id] = id
		report.Categories.recordImport()
	}
	return ids, nil
}

type ruleKey struct {
	pattern    string
	matchField string
	direction  string
	categoryID int64
}

type existingRule struct {
	id          int64
	key         ruleKey
	hasCategory bool
}

// incrementalRules maps rules that already exist (same pattern, match field,
// direction and mapped category) and inserts the rest. A rule whose category is
// neither imported nor matched is an orphan.
func incrementalRules(
	ctx context.Context,
	transaction *sql.Tx,
	report *FinDeskImportReport,
	rows []ruleRow,
	categoryIDs map[int64]int64,
) error {
	existing, err := queryAll(ctx, transaction,
		`SELECT id, pattern, match_field, direction, category_id
		 FROM rules ORDER BY id`,
		func(values []any) (existingRule, error) {
			categoryID, err := optionalInt64Value(values[4])
			if err != nil {
				return existingRule{}, err
			}
			rule := existingRule{
				id: mustInt64(values[0]),
				key: ruleKey{
					pattern:    textValue(mustOptionalString(values[1])),
					matchField: textValue(mustOptionalString(values[2])),
					direction:  textValue(mustOptionalString(values[3])),
				},
			}
			if categoryID != nil {
				rule.key.categoryID = *categoryID
				rule.hasCategory = true
			}
			return rule, nil
		},
	)
	if err != nil {
		return err
	}
	present := make(map[ruleKey]struct{}, len(existing))
	for _, row := range existing {
		if row.hasCategory {
			present[row.key] = struct{}{}
		}
	}

	for _, row := range rows {
		values, err := ruleValuesFrom(row)
		if err != nil {
			report.Rules.recordInvalid()
			continue
		}
		categoryID, mapped := categoryIDs[values.categoryID]
		if !mapped {
			report.Rules.recordOrphan()
			continue
		}
		key := ruleKey{
			pattern:    values.pattern,
			matchField: values.matchField.AsStr(),
			direction:  values.direction.AsStr(),
			categoryID: categoryID,
		}
		if _, exists := present[key]; exists {
			report.Rules.recordPresent()
			continue
		}
		if _, err := transaction.ExecContext(
			ctx,
			`INSERT INTO rules (
			    pattern, category_id, priority, auto_apply, match_field, direction, tax_relevant
			 ) VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7)`,
			values.pattern,
			categoryID,
			values.priority,
			repo.ToIntBool(values.autoApply),
			values.matchField.AsStr(),
			values.direction.AsStr(),
			repo.ToOptionalIntBool(values.taxRelevant),
		); err != nil {
			return newDatabaseError(err)
		}
		present[key] = struct{}{}
		report.Rules.recordImport()
	}
	return nil
}

// accountHashKey identifies one booking on one account.
type accountHashKey struct {
	accountID int64
	hash      string
}

// accountDateAmountKey identifies the existing Finglass bookings of one
// account by booking date and amount, the fallback when the hashes disagree.
type accountDateAmountKey struct {
	accountID   int64
	bookingDate string
	amountMinor int64
}

// existingDeletedBookings reads Finglass's deleted bookings: hashes the user
// already deleted stay deleted.
func existingDeletedBookings(ctx context.Context, transaction *sql.Tx) (map[accountHashKey]struct{}, error) {
	rows, err := queryAll(ctx, transaction,
		"SELECT account_id, import_hash FROM deleted_bookings",
		func(values []any) (accountHashKey, error) {
			return accountHashKey{
				accountID: mustInt64(values[0]),
				hash:      textValue(mustOptionalString(values[1])),
			}, nil
		},
	)
	if err != nil {
		return nil, err
	}
	deleted := make(map[accountHashKey]struct{}, len(rows))
	for _, row := range rows {
		deleted[row] = struct{}{}
	}
	return deleted, nil
}

// incrementalTransactions inserts only the bookings Finglass does not have
// yet, in two passes.
//
// Pass one matches per (mapped account, import hash) by count, because
// identical bookings on one day share a hash: of the FinDesk rows in id
// order, the first `have` map to the existing Finglass rows (paired in
// Finglass id order) and count as present. A hash in Finglass's
// deleted_bookings is never inserted; its rows count as present.
//
// Pass two catches the bookings pass one would insert although Finglass
// already has them: Finglass's own sync uses the same hash formula but can
// feed it different inputs (bank booking id, running balance, prima nota,
// purpose text), so the same real booking can carry two hashes. Only for
// accounts Finglass already had, the first n of those bookings by FinDesk id
// map onto the n existing Finglass rows of the same account, booking date and
// amount that pass one did not pair, in Finglass id order, and count as
// present too. Everything still unmatched is inserted, in FinDesk row order,
// so the inserted bookings get their ids in the same order on every run.
func incrementalTransactions(
	ctx context.Context,
	transaction *sql.Tx,
	report *FinDeskImportReport,
	rows []transactionRow,
	accountIDs map[int64]int64,
	categoryIDs map[int64]int64,
	insertedAccounts map[int64]struct{},
	deleted map[accountHashKey]struct{},
	offset *time.Location,
) (map[int64]int64, error) {
	existing, err := queryAll(ctx, transaction,
		"SELECT id, account_id, import_hash, booking_date, amount_minor FROM transactions ORDER BY id",
		func(values []any) (existingTransaction, error) {
			return existingTransaction{
				id:          mustInt64(values[0]),
				accountID:   mustInt64(values[1]),
				hash:        textValue(mustOptionalString(values[2])),
				bookingDate: textValue(mustOptionalString(values[3])),
				amountMinor: mustInt64(values[4]),
			}, nil
		},
	)
	if err != nil {
		return nil, err
	}
	byKey := make(map[accountHashKey][]int64)
	byDateAmount := make(map[accountDateAmountKey][]int64)
	for _, row := range existing {
		key := accountHashKey{accountID: row.accountID, hash: row.hash}
		byKey[key] = append(byKey[key], row.id)
		dateAmount := accountDateAmountKey{
			accountID:   row.accountID,
			bookingDate: row.bookingDate,
			amountMinor: row.amountMinor,
		}
		byDateAmount[dateAmount] = append(byDateAmount[dateAmount], row.id)
	}

	type groupEntry struct {
		row     transactionRow
		values  transactionValues
		account int64
	}
	groups := make(map[accountHashKey][]groupEntry)
	// order keeps the keys in FinDesk row order, so the inserted bookings get
	// their ids in the same order on every run.
	var order []accountHashKey
	for _, row := range rows {
		values, err := transactionValuesFrom(row, offset)
		if err != nil {
			if errors.Is(err, errFractionalAmount) {
				report.Transactions.recordFractional()
			} else {
				report.Transactions.recordInvalid()
			}
			continue
		}
		accountID, mapped := accountIDs[values.accountID]
		if !mapped {
			report.Transactions.recordOrphan()
			continue
		}
		key := accountHashKey{accountID: accountID, hash: values.importHash}
		if _, seen := groups[key]; !seen {
			order = append(order, key)
		}
		groups[key] = append(groups[key], groupEntry{row: row, values: values, account: accountID})
	}

	// pending holds the bookings pass one would insert, in FinDesk row
	// order; matched says pass two paired one of them after all.
	type pendingEntry struct {
		entry    groupEntry
		fallback accountDateAmountKey
		matched  bool
	}

	ids := make(map[int64]int64, len(rows))
	// used holds the Finglass booking ids the passes have paired, so no
	// existing row is matched twice.
	used := make(map[int64]struct{})
	var pending []pendingEntry
	for _, key := range order {
		entries := groups[key]
		if _, isDeleted := deleted[key]; isDeleted {
			for range entries {
				report.Transactions.recordPresent()
			}
			continue
		}
		existingIDs := byKey[key]
		for index, entry := range entries {
			if index < len(existingIDs) {
				ids[entry.row.id] = existingIDs[index]
				used[existingIDs[index]] = struct{}{}
				report.Transactions.recordPresent()
				continue
			}
			pending = append(pending, pendingEntry{
				entry: entry,
				fallback: accountDateAmountKey{
					accountID:   entry.account,
					bookingDate: entry.values.bookingDate,
					amountMinor: entry.values.amountMinor,
				},
			})
		}
	}

	// Pass two runs only for accounts Finglass already had: the bookings of
	// an account inserted in this run are all new to Finglass, so they are
	// inserted, never paired.
	var fallbackOrder []accountDateAmountKey
	fallbackGroups := make(map[accountDateAmountKey][]int)
	for index, item := range pending {
		if _, inserted := insertedAccounts[item.entry.values.accountID]; inserted {
			continue
		}
		if _, seen := fallbackGroups[item.fallback]; !seen {
			fallbackOrder = append(fallbackOrder, item.fallback)
		}
		fallbackGroups[item.fallback] = append(fallbackGroups[item.fallback], index)
	}
	for _, key := range fallbackOrder {
		pendingIndexes := fallbackGroups[key]
		candidates := unusedIDs(byDateAmount[key], used)
		count := min(len(pendingIndexes), len(candidates))
		for index := range count {
			id := candidates[index]
			match := &pending[pendingIndexes[index]]
			match.matched = true
			ids[match.entry.row.id] = id
			used[id] = struct{}{}
			report.Transactions.recordPresent()
			report.TransactionsMatchedByDateAndAmount++
		}
	}

	for index := range pending {
		if pending[index].matched {
			continue
		}
		entry := pending[index].entry
		id, err := insertReturningID(
			ctx,
			transaction,
			`INSERT INTO transactions (
			    account_id, booking_date, amount_minor, currency, balance_after_minor, partner_name,
			    purpose, category_id, import_hash, created_at, is_new, tax_override
			 ) VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12)`,
			entry.account,
			entry.values.bookingDate,
			entry.values.amountMinor,
			entry.values.currency.String(),
			entry.values.balanceAfterMinor,
			entry.values.partnerName,
			entry.values.purpose,
			mappedID(entry.values.categoryID, categoryIDs),
			entry.values.importHash,
			entry.values.createdAt,
			repo.ToIntBool(entry.values.isNew),
			repo.ToOptionalIntBool(entry.values.taxOverride),
		)
		if err != nil {
			return nil, err
		}
		ids[entry.row.id] = id
		report.Transactions.recordImport()
	}
	return ids, nil
}

// unusedIDs returns the ids in ids that nothing has paired yet, in order.
func unusedIDs(ids []int64, used map[int64]struct{}) []int64 {
	unused := make([]int64, 0, len(ids))
	for _, id := range ids {
		if _, isUsed := used[id]; !isUsed {
			unused = append(unused, id)
		}
	}
	return unused
}

type existingTransaction struct {
	id          int64
	accountID   int64
	hash        string
	bookingDate string
	amountMinor int64
}

// incrementalDeletedBookings inserts only the deleted bookings Finglass does
// not remember yet.
func incrementalDeletedBookings(
	ctx context.Context,
	transaction *sql.Tx,
	report *FinDeskImportReport,
	rows []deletedBookingRow,
	accountIDs map[int64]int64,
	deleted map[accountHashKey]struct{},
	offset *time.Location,
) error {
	for _, row := range rows {
		values, err := deletedValuesFrom(row, offset)
		if err != nil {
			report.DeletedBookings.recordInvalid()
			continue
		}
		accountID, mapped := accountIDs[values.accountID]
		if !mapped {
			report.DeletedBookings.recordOrphan()
			continue
		}
		key := accountHashKey{accountID: accountID, hash: values.importHash}
		if _, present := deleted[key]; present {
			report.DeletedBookings.recordPresent()
			continue
		}
		if _, err := transaction.ExecContext(
			ctx,
			"INSERT INTO deleted_bookings (account_id, import_hash, deleted_at) VALUES (?1, ?2, ?3)",
			accountID,
			values.importHash,
			values.deletedAt,
		); err != nil {
			return newDatabaseError(err)
		}
		deleted[key] = struct{}{}
		report.DeletedBookings.recordImport()
	}
	return nil
}

// incrementalPendingBookings inserts pending bookings only for accounts
// inserted in this run; the pending bookings of accounts that already existed
// belong to Finglass's own sync.
func incrementalPendingBookings(
	ctx context.Context,
	transaction *sql.Tx,
	report *FinDeskImportReport,
	rows []pendingBookingRow,
	accountIDs map[int64]int64,
	insertedAccounts map[int64]struct{},
	offset *time.Location,
) error {
	for _, row := range rows {
		values, err := pendingValuesFrom(row, offset)
		if err != nil {
			if errors.Is(err, errFractionalAmount) {
				report.PendingBookings.recordFractional()
			} else {
				report.PendingBookings.recordInvalid()
			}
			continue
		}
		accountID, mapped := accountIDs[values.accountID]
		if !mapped {
			report.PendingBookings.recordOrphan()
			continue
		}
		if _, inserted := insertedAccounts[values.accountID]; !inserted {
			report.PendingBookings.recordPresent()
			continue
		}
		if _, err := transaction.ExecContext(
			ctx,
			`INSERT INTO pending_bookings (
			    account_id, booking_date, value_date, amount_minor, currency, partner_name, purpose,
			    fetched_at
			 ) VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8)`,
			accountID,
			values.bookingDate,
			values.valueDate,
			values.amountMinor,
			values.currency.String(),
			values.partnerName,
			values.purpose,
			values.fetchedAt,
		); err != nil {
			return newDatabaseError(err)
		}
		report.PendingBookings.recordImport()
	}
	return nil
}

type documentKey struct {
	fileName   string
	uploadedAt string
}

type existingDocument struct {
	id  int64
	key documentKey
}

// incrementalDocuments maps documents that already exist (same file name and
// upload time) without copying their file, and copies and inserts the rest.
func incrementalDocuments(
	ctx context.Context,
	transaction *sql.Tx,
	report *FinDeskImportReport,
	rows []documentRow,
	transactionIDs map[int64]int64,
	findeskDataDir string,
	targetDocumentsDir string,
	offset *time.Location,
	copies *copiedFiles,
) (map[int64]int64, map[int64]struct{}, error) {
	existing, err := queryAll(ctx, transaction,
		"SELECT id, file_name, uploaded_at FROM documents ORDER BY id",
		func(values []any) (existingDocument, error) {
			return existingDocument{
				id: mustInt64(values[0]),
				key: documentKey{
					fileName:   textValue(mustOptionalString(values[1])),
					uploadedAt: textValue(mustOptionalString(values[2])),
				},
			}, nil
		},
	)
	if err != nil {
		return nil, nil, err
	}
	existingDocuments := make(map[documentKey]int64, len(existing))
	for _, row := range existing {
		if _, present := existingDocuments[row.key]; !present {
			existingDocuments[row.key] = row.id
		}
	}

	documentsRoot := resolveDocumentsRoot(findeskDataDir)

	ids := make(map[int64]int64, len(rows))
	copied := make(map[int64]struct{})
	for _, row := range rows {
		values, err := documentValuesFrom(row, offset)
		if err != nil {
			report.Documents.Skipped++
			report.Documents.SkippedInvalid++
			continue
		}

		if id, present := existingDocuments[documentKey{values.fileName, values.uploadedAt}]; present {
			ids[row.id] = id
			report.Documents.recordPresent()
			continue
		}

		file, status := resolveDocumentFile(documentsRoot, row.filePath)
		switch status {
		case documentMissing:
			report.Documents.Skipped++
			report.Documents.Missing++
			continue
		case documentRefused:
			report.Documents.Skipped++
			report.Documents.Refused++
			continue
		}

		destination, err := copyDocumentFile(targetDocumentsDir, file, values.fileName, copies)
		if err != nil {
			return nil, nil, err
		}

		id, err := insertReturningID(
			ctx,
			transaction,
			`INSERT INTO documents (
			    file_name, stored_path, mime_type, uploaded_at, transaction_id
			 ) VALUES (?1, ?2, ?3, ?4, ?5)`,
			values.fileName,
			destination,
			values.mimeType,
			values.uploadedAt,
			mappedID(values.linkedTransactionID, transactionIDs),
		)
		if err != nil {
			return nil, nil, err
		}
		ids[row.id] = id
		copied[row.id] = struct{}{}
		report.Documents.Copied++
	}
	return ids, copied, nil
}

// incrementalOCRTexts inserts OCR texts only for documents copied in this run.
// A text whose document already exists counts as present; one whose document
// is not in Finglass at all is an orphan.
func incrementalOCRTexts(
	ctx context.Context,
	transaction *sql.Tx,
	report *FinDeskImportReport,
	rows []ocrTextRow,
	documentIDs map[int64]int64,
	copiedDocuments map[int64]struct{},
) error {
	for _, row := range rows {
		values, err := ocrValuesFrom(row)
		if err != nil {
			report.OCRTexts.recordInvalid()
			continue
		}
		if values.documentID == nil {
			report.OCRTexts.recordOrphan()
			continue
		}
		if _, isCopied := copiedDocuments[*values.documentID]; isCopied {
			if _, err := transaction.ExecContext(
				ctx,
				`INSERT INTO ocr_texts (document_id, content, language, confidence)
				 VALUES (?1, ?2, ?3, ?4)`,
				documentIDs[*values.documentID],
				values.content,
				values.language,
				values.confidence,
			); err != nil {
				return newDatabaseError(err)
			}
			report.OCRTexts.recordImport()
			continue
		}
		if _, exists := documentIDs[*values.documentID]; exists {
			report.OCRTexts.recordPresent()
			continue
		}
		report.OCRTexts.recordOrphan()
	}
	return nil
}

// incrementalSettings leaves keys that already exist alone and inserts the
// rest through the full path's allow-list and theme conversion.
func incrementalSettings(
	ctx context.Context,
	transaction *sql.Tx,
	report *FinDeskImportReport,
	rows []settingRow,
) error {
	existing, err := queryAll(ctx, transaction,
		"SELECT key FROM settings",
		func(values []any) (string, error) {
			return textValue(mustOptionalString(values[0])), nil
		},
	)
	if err != nil {
		return err
	}
	present := make(map[string]struct{}, len(existing))
	for _, key := range existing {
		present[key] = struct{}{}
	}

	for _, row := range rows {
		if row.key == nil || row.value == nil {
			report.Settings.Skipped++
			continue
		}

		key := *row.key
		value := *row.value
		if key == "ui.dark_theme" {
			theme, ok := convertTheme(value)
			if !ok {
				report.Settings.Skipped++
				continue
			}
			key = prefs.ThemeKey
			value = theme
		} else if !containsSetting(settingsAllowlist, key) {
			report.Settings.Skipped++
			continue
		}

		if _, exists := present[key]; exists {
			report.Settings.recordPresent()
			continue
		}
		if _, err := transaction.ExecContext(
			ctx,
			`INSERT INTO settings (key, value) VALUES (?1, ?2)
			 ON CONFLICT (key) DO NOTHING`,
			key,
			value,
		); err != nil {
			return newDatabaseError(err)
		}
		present[key] = struct{}{}
		report.Settings.Imported++
	}
	return nil
}
