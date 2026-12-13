// Tests for the incremental FinDesk import into a profile that already holds
// data: only what is missing is added, and nothing existing changes.
package findeskimport

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MaMissaoui/Finglass/internal/core/audit"
	"github.com/MaMissaoui/Finglass/internal/core/db"
	"github.com/MaMissaoui/Finglass/internal/core/db/kdftest"
	"github.com/MaMissaoui/Finglass/internal/core/i18n"
	"github.com/MaMissaoui/Finglass/internal/core/model"
	"github.com/MaMissaoui/Finglass/internal/core/repo/transactions"
)

// dumpRows renders every row of a statement, one line per row, values joined
// with "|" and NULL as "<NULL>".
func dumpRows(t *testing.T, database *db.Database, statement string) string {
	t.Helper()

	var builder strings.Builder
	err := database.WithConn(context.Background(), func(ctx context.Context, conn *sql.Conn) error {
		rows, err := conn.QueryContext(ctx, statement)
		if err != nil {
			return err
		}
		defer func() {
			_ = rows.Close()
		}()
		columns, err := rows.Columns()
		if err != nil {
			return err
		}
		for rows.Next() {
			values := make([]any, len(columns))
			destinations := make([]any, len(columns))
			for index := range values {
				destinations[index] = &values[index]
			}
			if err := rows.Scan(destinations...); err != nil {
				return err
			}
			for index, value := range values {
				if index > 0 {
					builder.WriteByte('|')
				}
				switch typed := value.(type) {
				case nil:
					builder.WriteString("<NULL>")
				case string:
					builder.WriteString(typed)
				case []byte:
					builder.Write(typed)
				default:
					fmt.Fprintf(&builder, "%v", typed)
				}
			}
			builder.WriteByte('\n')
		}
		return rows.Err()
	})
	if err != nil {
		t.Fatalf("%s: %v", statement, err)
	}
	return builder.String()
}

// importedTables are the tables an import fills, with their ordering column.
var importedTables = map[string]string{
	"account_groups":   "id",
	"bank_connections": "id",
	"accounts":         "id",
	"categories":       "id",
	"rules":            "id",
	"transactions":     "id",
	"deleted_bookings": "id",
	"pending_bookings": "id",
	"documents":        "id",
	"ocr_texts":        "id",
	"settings":         "key",
}

func dumpImportedTables(t *testing.T, database *db.Database) map[string]string {
	t.Helper()
	dumps := make(map[string]string, len(importedTables))
	for table, order := range importedTables {
		dumps[table] = dumpRows(t, database, "SELECT * FROM "+table+" ORDER BY "+order)
	}
	return dumps
}

func documentFileCount(t *testing.T, documentsDir string) int {
	t.Helper()
	entries, err := os.ReadDir(documentsDir)
	if err != nil {
		t.Fatalf("read documents dir: %v", err)
	}
	count := 0
	for _, entry := range entries {
		if entry.Type().IsRegular() {
			count++
		}
	}
	return count
}

// TestTheSameImportTwiceChangesNothingButTheAuditRow is the idempotent case:
// the second run inserts nothing, every table's contents stay identical and
// the present counts equal the rows the first run imported.
func TestTheSameImportTwiceChangesNothingButTheAuditRow(t *testing.T) {
	kdftest.RealKDF(t)

	fixture := importedFixture(t)
	database := fixture.db

	before := dumpImportedTables(t, database)
	auditBefore := scalarInt64(t, database, "SELECT count(*) FROM audit_log")
	filesBefore := documentFileCount(t, fixture.documentsDir)

	report, err := importInto(t, database, fixture.documentsDir, fixture.sourceDir)
	if err != nil {
		t.Fatalf("second Import: %v", err)
	}
	if !report.Incremental {
		t.Fatal("the second import ran the full path")
	}

	after := dumpImportedTables(t, database)
	for table := range importedTables {
		if after[table] != before[table] {
			t.Errorf("%s changed:\nbefore:\n%s\nafter:\n%s", table, before[table], after[table])
		}
	}
	if got := scalarInt64(t, database, "SELECT count(*) FROM audit_log"); got != auditBefore+1 {
		t.Errorf("audit entries = %d, want %d", got, auditBefore+1)
	}
	if got := documentFileCount(t, fixture.documentsDir); got != filesBefore {
		t.Errorf("documents dir has %d files, want %d", got, filesBefore)
	}

	// Nothing was inserted, and everything the first run imported is present.
	imported := map[string]int{
		"AccountGroups":   report.AccountGroups.Imported,
		"BankConnections": report.BankConnections.Imported,
		"Accounts":        report.Accounts.Imported,
		"Categories":      report.Categories.Imported,
		"Rules":           report.Rules.Imported,
		"Transactions":    report.Transactions.Imported,
		"DeletedBookings": report.DeletedBookings.Imported,
		"PendingBookings": report.PendingBookings.Imported,
	}
	for table, count := range imported {
		if count != 0 {
			t.Errorf("%s imported = %d, want 0", table, count)
		}
	}
	if report.Documents.Copied != 0 {
		t.Errorf("documents copied = %d, want 0", report.Documents.Copied)
	}
	if report.Settings.Imported != 0 {
		t.Errorf("settings imported = %d, want 0", report.Settings.Imported)
	}

	present := map[string]int{
		"account_groups":   report.AccountGroups.Present,
		"bank_connections": report.BankConnections.Present,
		"accounts":         report.Accounts.Present,
		"categories":       report.Categories.Present,
		"rules":            report.Rules.Present,
		"transactions":     report.Transactions.Present,
		"deleted_bookings": report.DeletedBookings.Present,
		"pending_bookings": report.PendingBookings.Present,
		"documents":        report.Documents.Present,
		"ocr_texts":        report.OCRTexts.Present,
		"settings":         report.Settings.Present,
	}
	want := map[string]int{
		"account_groups":   1,
		"bank_connections": 2,
		"accounts":         3,
		"categories":       3,
		"rules":            2,
		"transactions":     8,
		"deleted_bookings": 1,
		"pending_bookings": 1,
		"documents":        1,
		"ocr_texts":        1,
		"settings":         8,
	}
	for table, expected := range want {
		if present[table] != expected {
			t.Errorf("%s present = %d, want %d", table, present[table], expected)
		}
	}
	if got := report.TotalPresent(); got != 31 {
		t.Errorf("total present = %d, want 31", got)
	}
	// The rows the first import skipped are skipped again, never counted as
	// present.
	if report.Rules.Skipped != 2 || report.Transactions.Skipped != 2 ||
		report.Documents.Skipped != 2 || report.Settings.Skipped != 2 {
		t.Errorf("skipped = rules %d, transactions %d, documents %d, settings %d",
			report.Rules.Skipped, report.Transactions.Skipped,
			report.Documents.Skipped, report.Settings.Skipped)
	}
}

// TestNewBookingsCategoriesAndAccountsAreAddedWithMappedIds adds rows to the
// FinDesk source and checks that exactly those are inserted, with their
// foreign keys pointing at the mapped Finglass rows.
func TestNewBookingsCategoriesAndAccountsAreAddedWithMappedIds(t *testing.T) {
	kdftest.RealKDF(t)

	fixture := importedFixture(t)
	database := fixture.db
	execOnSource(t, fixture.sourceDir,
		"INSERT INTO categories (id, name, color) VALUES (4, 'Travel', '#3366CC')",
		`INSERT INTO accounts (id, bank_access_id, iban, balance, currency, account_type, name)
		 VALUES (4, 1, 'DE02120300000000202052', 0.0, 'EUR', 'checking', 'Reisen')`,
		`INSERT INTO transactions (id, account_id, date, amount, currency, partner_name, purpose,
		     category_id, hash, created_at, is_new)
		 VALUES (11, 4, '2026-10-02', -42.00, 'EUR', 'New shop', 'new booking 1', 4,
		     'h-new-1', '2026-10-18 09:30:15.123', 0)`,
		`INSERT INTO transactions (id, account_id, date, amount, currency, partner_name, purpose,
		     category_id, hash, created_at, is_new)
		 VALUES (12, 4, '2026-10-02', -7.50, 'EUR', 'New shop', 'new booking 2', 4,
		     'h-new-2', '2026-10-18 09:30:15.123', 0)`,
		`INSERT INTO transactions (id, account_id, date, amount, currency, partner_name, purpose,
		     category_id, hash, created_at, is_new)
		 VALUES (13, 1, '2026-10-02', -1.00, 'EUR', 'Old shop', 'new booking 3', 1,
		     'h-new-3', '2026-10-18 09:30:15.123', 0)`,
	)

	report, err := importInto(t, database, fixture.documentsDir, fixture.sourceDir)
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if !report.Incremental {
		t.Fatal("the import ran the full path")
	}

	if report.Categories.Imported != 1 || report.Categories.Present != 3 {
		t.Errorf("categories = %+v, want 1 imported and 3 present", report.Categories)
	}
	if report.Accounts.Imported != 1 || report.Accounts.Present != 3 {
		t.Errorf("accounts = %+v, want 1 imported and 3 present", report.Accounts)
	}
	if report.Transactions.Imported != 3 || report.Transactions.Present != 8 {
		t.Errorf("transactions = %+v, want 3 imported and 8 present", report.Transactions)
	}

	travel := scalarInt64(t, database, "SELECT id FROM categories WHERE name = 'Travel'")
	newAccount := scalarInt64(
		t,
		database,
		"SELECT id FROM accounts WHERE iban = 'DE02120300000000202052'",
	)
	if travel == 0 || newAccount == 0 {
		t.Fatalf("travel category = %d, new account = %d", travel, newAccount)
	}

	got := dumpRows(
		t,
		database,
		"SELECT account_id, category_id, partner_name, purpose FROM transactions "+
			"WHERE import_hash IN ('h-new-1', 'h-new-2', 'h-new-3') ORDER BY import_hash",
	)
	want := fmt.Sprintf(
		"%d|%d|New shop|new booking 1\n%d|%d|New shop|new booking 2\n1|1|Old shop|new booking 3\n",
		newAccount, travel, newAccount, travel,
	)
	if got != want {
		t.Errorf("new transactions =\n%s\nwant\n%s", got, want)
	}
	if got, want := scalarInt64(t, database, "SELECT count(*) FROM transactions"), int64(11); got != want {
		t.Errorf("transactions = %d, want %d", got, want)
	}
	// The bookings the profile already had keep their category.
	if got := scalarInt64(
		t,
		database,
		"SELECT count(*) FROM transactions WHERE id = 1 AND category_id = 1",
	); got != 1 {
		t.Errorf("the matched booking lost its category: %d", got)
	}
}

// TestRowsWhoseIdsClashWithFinglassRowsAreInsertedAnyway creates Finglass rows
// with the ids the FinDesk source uses for its new rows. The incremental import
// must not hit a constraint, must map every foreign key correctly and must
// leave the Finglass rows alone.
func TestRowsWhoseIdsClashWithFinglassRowsAreInsertedAnyway(t *testing.T) {
	kdftest.RealKDF(t)

	fixture := importedFixture(t)
	database := fixture.db
	execOnSource(t, fixture.sourceDir,
		"INSERT INTO categories (id, name, color) VALUES (5, 'Clash category', '#3366CC')",
		`INSERT INTO accounts (id, bank_access_id, iban, balance, currency, account_type, name)
		 VALUES (4, 1, 'DE02120300000000202053', 0.0, 'EUR', 'checking', 'Clash account')`,
		`INSERT INTO transactions (id, account_id, date, amount, currency, partner_name, purpose,
		     category_id, hash, created_at, is_new)
		 VALUES (12, 4, '2026-10-02', -3.00, 'EUR', 'Clash shop', 'clash booking 1', 5,
		     'h-clash-1', '2026-10-18 09:30:15.123', 0)`,
		`INSERT INTO transactions (id, account_id, date, amount, currency, partner_name, purpose,
		     category_id, hash, created_at, is_new)
		 VALUES (13, 4, '2026-10-02', -4.00, 'EUR', 'Clash shop', 'clash booking 2', 5,
		     'h-clash-2', '2026-10-18 09:30:15.123', 0)`,
	)

	// Finglass rows that take the ids the source uses for its new rows.
	err := database.WithConn(context.Background(), func(ctx context.Context, conn *sql.Conn) error {
		for _, statement := range []string{
			`INSERT INTO categories (id, name, color)
			 VALUES (5, 'Finglass category', '#ABCDEF')`,
			`INSERT INTO accounts (id, name, iban, currency, account_type, balance_minor)
			 VALUES (4, 'Finglass account', 'DE1111', 'EUR', 'checking', 0)`,
			`INSERT INTO transactions (id, account_id, booking_date, amount_minor, currency,
			     import_hash, created_at)
			 VALUES (12, 4, '2026-11-01', -100, 'EUR', 'h-finglass-own',
			     '2026-11-01T10:00:00+01:00')`,
		} {
			if _, err := conn.ExecContext(ctx, statement); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("seed Finglass rows: %v", err)
	}

	finglassAccount := dumpRows(
		t,
		database,
		"SELECT id, name, iban, balance_minor FROM accounts WHERE id = 4",
	)
	finglassTransaction := dumpRows(
		t,
		database,
		"SELECT id, account_id, amount_minor, import_hash FROM transactions WHERE id = 12",
	)

	report, err := importInto(t, database, fixture.documentsDir, fixture.sourceDir)
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if !report.Incremental {
		t.Fatal("the import ran the full path")
	}
	if report.Categories.Imported != 1 || report.Accounts.Imported != 1 ||
		report.Transactions.Imported != 2 {
		t.Errorf("imports = categories %d, accounts %d, transactions %d",
			report.Categories.Imported, report.Accounts.Imported, report.Transactions.Imported)
	}

	// The Finglass-created rows are untouched.
	if got := dumpRows(
		t,
		database,
		"SELECT id, name, iban, balance_minor FROM accounts WHERE id = 4",
	); got != finglassAccount {
		t.Errorf("the Finglass account changed: %q", got)
	}
	if got := dumpRows(
		t,
		database,
		"SELECT id, account_id, amount_minor, import_hash FROM transactions WHERE id = 12",
	); got != finglassTransaction {
		t.Errorf("the Finglass transaction changed: %q", got)
	}

	// The new rows carry SQLite-assigned ids and correct foreign keys.
	clashAccount := scalarInt64(
		t,
		database,
		"SELECT id FROM accounts WHERE iban = 'DE02120300000000202053'",
	)
	clashCategory := scalarInt64(
		t,
		database,
		"SELECT id FROM categories WHERE name = 'Clash category'",
	)
	if clashAccount == 0 || clashCategory == 0 {
		t.Fatalf("clash account = %d, clash category = %d", clashAccount, clashCategory)
	}
	if clashAccount == 4 {
		t.Error("the clash account reused the Finglass account's id 4")
	}
	got := dumpRows(
		t,
		database,
		"SELECT account_id, category_id, partner_name FROM transactions "+
			"WHERE import_hash IN ('h-clash-1', 'h-clash-2') ORDER BY import_hash",
	)
	want := fmt.Sprintf(
		"%d|%d|Clash shop\n%d|%d|Clash shop\n",
		clashAccount, clashCategory, clashAccount, clashCategory,
	)
	if got != want {
		t.Errorf("clash transactions =\n%s\nwant\n%s", got, want)
	}
}

// TestSameDayDuplicatesImportOnlyTheMissingOnes covers three identical
// bookings with one shared hash: Finglass has one, so two are added; a third
// run adds nothing.
func TestSameDayDuplicatesImportOnlyTheMissingOnes(t *testing.T) {
	kdftest.RealKDF(t)

	sourceDir := fixtureCopy(t)
	execOnSource(t, sourceDir,
		`INSERT INTO transactions (id, account_id, date, amount, currency, partner_name, purpose,
		     hash, created_at, is_new)
		 VALUES (11, 1, '2026-10-01', -5.00, 'EUR', 'Kiosk', 'same day', 'h-same-day',
		     '2026-10-18 09:30:15.123', 0)`,
	)
	target, documentsDir := newTarget(t)
	if _, err := importInto(t, target, documentsDir, sourceDir); err != nil {
		t.Fatalf("first Import: %v", err)
	}

	execOnSource(t, sourceDir,
		`INSERT INTO transactions (id, account_id, date, amount, currency, partner_name, purpose,
		     hash, created_at, is_new)
		 VALUES (12, 1, '2026-10-01', -5.00, 'EUR', 'Kiosk', 'same day', 'h-same-day',
		     '2026-10-18 09:30:15.123', 0)`,
		`INSERT INTO transactions (id, account_id, date, amount, currency, partner_name, purpose,
		     hash, created_at, is_new)
		 VALUES (13, 1, '2026-10-01', -5.00, 'EUR', 'Kiosk', 'same day', 'h-same-day',
		     '2026-10-18 09:30:15.123', 0)`,
	)

	report, err := importInto(t, target, documentsDir, sourceDir)
	if err != nil {
		t.Fatalf("second Import: %v", err)
	}
	if report.Transactions.Imported != 2 {
		t.Errorf("transactions imported = %d, want 2", report.Transactions.Imported)
	}
	if report.Transactions.Present != 9 {
		t.Errorf("transactions present = %d, want 9 (the first import's 8 plus one duplicate)",
			report.Transactions.Present)
	}
	if got := scalarInt64(
		t,
		target,
		"SELECT count(*) FROM transactions WHERE import_hash = 'h-same-day'",
	); got != 3 {
		t.Errorf("same-day bookings = %d, want 3", got)
	}

	report, err = importInto(t, target, documentsDir, sourceDir)
	if err != nil {
		t.Fatalf("third Import: %v", err)
	}
	if report.Transactions.Imported != 0 {
		t.Errorf("transactions imported = %d, want 0", report.Transactions.Imported)
	}
	if report.Transactions.Present != 11 {
		t.Errorf("transactions present = %d, want 11", report.Transactions.Present)
	}
	if got := scalarInt64(
		t,
		target,
		"SELECT count(*) FROM transactions WHERE import_hash = 'h-same-day'",
	); got != 3 {
		t.Errorf("same-day bookings = %d, want 3", got)
	}
}

// TestABookingDeletedInFinglassIsNotBroughtBack deletes a booking the way the
// app does (row removed, hash remembered) and imports again.
func TestABookingDeletedInFinglassIsNotBroughtBack(t *testing.T) {
	kdftest.RealKDF(t)

	fixture := importedFixture(t)
	database := fixture.db

	if err := transactions.Delete(context.Background(), database, model.TransactionID(1)); err != nil {
		t.Fatalf("delete booking: %v", err)
	}
	if got := scalarInt64(t, database, "SELECT count(*) FROM transactions WHERE id = 1"); got != 0 {
		t.Fatalf("the booking was not deleted: %d", got)
	}
	if got := scalarInt64(t, database, "SELECT count(*) FROM transactions"); got != 7 {
		t.Fatalf("transactions = %d, want 7", got)
	}

	report, err := importInto(t, database, fixture.documentsDir, fixture.sourceDir)
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if report.Transactions.Imported != 0 {
		t.Errorf("transactions imported = %d, want 0", report.Transactions.Imported)
	}
	// The deleted booking counts as present: its hash is in deleted_bookings.
	if report.Transactions.Present != 8 {
		t.Errorf("transactions present = %d, want 8", report.Transactions.Present)
	}
	if got := scalarInt64(t, database, "SELECT count(*) FROM transactions WHERE id = 1"); got != 0 {
		t.Error("the deleted booking came back")
	}
	if got := scalarInt64(t, database, "SELECT count(*) FROM transactions"); got != 7 {
		t.Errorf("transactions = %d, want 7", got)
	}
}

// TestNothingExistingChangesAndOnlyTheMissingIsAdded edits Finglass rows the
// way the app would and checks that the incremental import leaves every edit
// alone and deletes no category.
func TestNothingExistingChangesAndOnlyTheMissingIsAdded(t *testing.T) {
	kdftest.RealKDF(t)

	fixture := importedFixture(t)
	database := fixture.db

	err := database.WithConn(context.Background(), func(ctx context.Context, conn *sql.Conn) error {
		for _, statement := range []string{
			"UPDATE categories SET name = 'Groceries', color = '#123456' WHERE id = 1",
			"UPDATE settings SET value = 'true' WHERE key = 'ui.sidebarCollapsed'",
			"UPDATE bank_connections SET server_url = 'https://edited.example.invalid/fints' WHERE id = 1",
			"UPDATE accounts SET balance_minor = 999, name = 'Edited name' WHERE id = 1",
			"UPDATE rules SET priority = 99 WHERE id = 1",
		} {
			if _, err := conn.ExecContext(ctx, statement); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("edit Finglass rows: %v", err)
	}

	report, err := importInto(t, database, fixture.documentsDir, fixture.sourceDir)
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if !report.Incremental {
		t.Fatal("the import ran the full path")
	}

	// Every edit is intact.
	if got := optionalText(t, database, "SELECT name FROM categories WHERE id = 1"); got == nil ||
		*got != "Groceries" {
		t.Errorf("category name = %v, want Groceries", got)
	}
	if got := optionalText(t, database, "SELECT color FROM categories WHERE id = 1"); got == nil ||
		*got != "#123456" {
		t.Errorf("category colour = %v, want #123456", got)
	}
	if got := optionalText(t, database, "SELECT value FROM settings WHERE key = 'ui.sidebarCollapsed'"); got == nil ||
		*got != "true" {
		t.Errorf("setting = %v, want true", got)
	}
	if got := optionalText(t, database, "SELECT server_url FROM bank_connections WHERE id = 1"); got == nil ||
		*got != "https://edited.example.invalid/fints" {
		t.Errorf("server URL = %v, want the edited one", got)
	}
	if got := optionalText(t, database, "SELECT name FROM accounts WHERE id = 1"); got == nil ||
		*got != "Edited name" {
		t.Errorf("account name = %v, want Edited name", got)
	}
	if got := scalarInt64(t, database, "SELECT balance_minor FROM accounts WHERE id = 1"); got != 999 {
		t.Errorf("account balance = %d, want 999", got)
	}
	if got := scalarInt64(t, database, "SELECT priority FROM rules WHERE id = 1"); got != 99 {
		t.Errorf("rule priority = %d, want 99", got)
	}

	// No category was deleted; the renamed category keeps its row and the
	// source's Food arrives as a new one.
	if got := scalarInt64(t, database, "SELECT count(*) FROM categories"); got != 4 {
		t.Errorf("categories = %d, want 4 (the edited three plus the new Food)", got)
	}
	if report.Categories.Imported != 1 || report.Categories.Present != 2 {
		t.Errorf("categories = %+v, want 1 imported (Food) and 2 present", report.Categories)
	}
	// The edited rule stays; the source's REWE rule now aims at the new Food
	// category, so it is added once more instead of matching the edited rule.
	if got := scalarInt64(t, database, "SELECT count(*) FROM rules"); got != 3 {
		t.Errorf("rules = %d, want 3 (the two existing plus the re-added REWE rule)", got)
	}
	if report.Rules.Imported != 1 || report.Rules.Present != 1 {
		t.Errorf("rules = %+v, want 1 imported and 1 present", report.Rules)
	}

	// Nothing else was added.
	if report.Accounts.Imported != 0 || report.BankConnections.Imported != 0 ||
		report.AccountGroups.Imported != 0 || report.Transactions.Imported != 0 ||
		report.DeletedBookings.Imported != 0 || report.PendingBookings.Imported != 0 ||
		report.Documents.Copied != 0 || report.OCRTexts.Imported != 0 ||
		report.Settings.Imported != 0 {
		t.Errorf("unexpected inserts: %+v", report)
	}
	if report.Settings.Present != 8 {
		t.Errorf("settings present = %d, want 8", report.Settings.Present)
	}
	if got := documentFileCount(t, fixture.documentsDir); got != 1 {
		t.Errorf("documents dir has %d files, want 1", got)
	}
}

// TestDocumentsAreCopiedOnlyOnceAndNewOnesFollow checks the second run copies
// no files, and that a new document arrives with its file, its link to the
// mapped transaction and its OCR text.
func TestDocumentsAreCopiedOnlyOnceAndNewOnesFollow(t *testing.T) {
	kdftest.RealKDF(t)

	fixture := importedFixture(t)
	database := fixture.db

	report, err := importInto(t, database, fixture.documentsDir, fixture.sourceDir)
	if err != nil {
		t.Fatalf("second Import: %v", err)
	}
	if report.Documents.Copied != 0 {
		t.Errorf("documents copied = %d, want 0", report.Documents.Copied)
	}
	if report.Documents.Present != 1 {
		t.Errorf("documents present = %d, want 1", report.Documents.Present)
	}
	if got := documentFileCount(t, fixture.documentsDir); got != 1 {
		t.Errorf("documents dir has %d files, want 1", got)
	}

	documentName := "22222222-3333-4444-5555-666666666666_new-receipt.pdf"
	if err := os.WriteFile(
		filepath.Join(fixture.sourceDir, "documents", documentName),
		[]byte("%PDF-1.4 new fixture"),
		0o600,
	); err != nil {
		t.Fatalf("write source document: %v", err)
	}
	execOnSource(t, fixture.sourceDir,
		`INSERT INTO documents (id, file_name, file_path, mime_type, upload_date, linked_transaction_id)
		 VALUES (4, 'new-receipt.pdf', '/Users/example/.findesk/documents/`+documentName+`',
		     'application/pdf', '2026-10-18 09:30:15.123', 1)`,
		`INSERT INTO ocr_texts (id, document_id, content, language, confidence)
		 VALUES (2, 4, 'New OCR text', 'en', 90.00)`,
	)

	report, err = importInto(t, database, fixture.documentsDir, fixture.sourceDir)
	if err != nil {
		t.Fatalf("third Import: %v", err)
	}
	if report.Documents.Copied != 1 {
		t.Errorf("documents copied = %d, want 1", report.Documents.Copied)
	}
	if got := documentFileCount(t, fixture.documentsDir); got != 2 {
		t.Errorf("documents dir has %d files, want 2", got)
	}

	stored := optionalText(
		t,
		database,
		"SELECT stored_path FROM documents WHERE file_name = 'new-receipt.pdf'",
	)
	if stored == nil {
		t.Fatal("the new document row is missing")
	}
	if filepath.Dir(*stored) != fixture.documentsDir {
		t.Errorf("stored parent = %q, want %q", filepath.Dir(*stored), fixture.documentsDir)
	}
	if got := scalarInt64(
		t,
		database,
		"SELECT transaction_id FROM documents WHERE file_name = 'new-receipt.pdf'",
	); got != 1 {
		t.Errorf("linked transaction = %d, want 1 (the mapped first booking)", got)
	}
	if got := optionalText(
		t,
		database,
		"SELECT content FROM ocr_texts WHERE document_id = "+
			"(SELECT id FROM documents WHERE file_name = 'new-receipt.pdf')",
	); got == nil || *got != "New OCR text" {
		t.Errorf("OCR content = %v, want New OCR text", got)
	}
}

// TestAFailedIncrementalTransactionRemovesCopiedFiles mirrors
// TestAFailedTransactionRemovesCopiedFiles for the incremental path: the copied
// file of the failing run is removed and the target keeps its data.
func TestAFailedIncrementalTransactionRemovesCopiedFiles(t *testing.T) {
	kdftest.RealKDF(t)

	fixture := importedFixture(t)
	database := fixture.db

	documentName := "33333333-4444-5555-6666-777777777777_failing.pdf"
	if err := os.WriteFile(
		filepath.Join(fixture.sourceDir, "documents", documentName),
		[]byte("%PDF-1.4 failing fixture"),
		0o600,
	); err != nil {
		t.Fatalf("write source document: %v", err)
	}
	execOnSource(t, fixture.sourceDir,
		`INSERT INTO documents (id, file_name, file_path, mime_type, upload_date)
		 VALUES (4, 'failing.pdf', '/Users/example/.findesk/documents/`+documentName+`',
		     'application/pdf', '2026-10-18 09:30:15.123')`,
	)

	err := database.WithConn(context.Background(), func(ctx context.Context, conn *sql.Conn) error {
		_, err := conn.ExecContext(
			ctx,
			`CREATE TRIGGER fail_audit BEFORE INSERT ON audit_log
			 BEGIN SELECT RAISE(ABORT, 'blocked'); END;`,
		)
		return err
	})
	if err != nil {
		t.Fatalf("create trigger: %v", err)
	}

	documentsBefore := scalarInt64(t, database, "SELECT count(*) FROM documents")
	ocrBefore := scalarInt64(t, database, "SELECT count(*) FROM ocr_texts")
	transactionsBefore := scalarInt64(t, database, "SELECT count(*) FROM transactions")

	_, err = importInto(t, database, fixture.documentsDir, fixture.sourceDir)
	var importError *FinDeskImportError
	if !errors.As(err, &importError) || importError.Kind != KindDatabase {
		t.Fatalf("Import = %v, want a database error", err)
	}

	if got := scalarInt64(t, database, "SELECT count(*) FROM documents"); got != documentsBefore {
		t.Errorf("documents = %d, want %d", got, documentsBefore)
	}
	if got := scalarInt64(t, database, "SELECT count(*) FROM ocr_texts"); got != ocrBefore {
		t.Errorf("ocr_texts = %d, want %d", got, ocrBefore)
	}
	if got := scalarInt64(t, database, "SELECT count(*) FROM transactions"); got != transactionsBefore {
		t.Errorf("transactions = %d, want %d", got, transactionsBefore)
	}
	if got := documentFileCount(t, fixture.documentsDir); got != 1 {
		t.Errorf("documents dir has %d files, want 1 (only the first run's)", got)
	}
}

// TestTheIncrementalAuditEntryNamesOnlyCounts checks the one new audit entry:
// it names the mode and counts, never account names, IBANs or booking texts.
func TestTheIncrementalAuditEntryNamesOnlyCounts(t *testing.T) {
	kdftest.RealKDF(t)

	fixture := importedFixture(t)
	database := fixture.db
	entriesBefore, err := audit.Recent(context.Background(), database, 100)
	if err != nil {
		t.Fatalf("Recent: %v", err)
	}

	report, err := importInto(t, database, fixture.documentsDir, fixture.sourceDir)
	if err != nil {
		t.Fatalf("Import: %v", err)
	}

	entries, err := audit.Recent(context.Background(), database, 100)
	if err != nil {
		t.Fatalf("Recent: %v", err)
	}
	if len(entries) != len(entriesBefore)+1 {
		t.Fatalf("audit entries = %d, want %d", len(entries), len(entriesBefore)+1)
	}
	entry := entries[0]
	if entry.Action != "FINDESK_IMPORTED" {
		t.Errorf("action = %q", entry.Action)
	}
	if entry.Actor != audit.ActorImport {
		t.Errorf("actor = %v, want import", entry.Actor)
	}
	if !strings.HasPrefix(entry.Details, "mode=incremental ") {
		t.Errorf("details = %q, want an incremental mode prefix", entry.Details)
	}
	if !strings.Contains(entry.Details, " present=31") {
		t.Errorf("details = %q, want present=31", entry.Details)
	}
	if !strings.Contains(entry.Details, "account_groups=0 bank_connections=0 accounts=0 categories=0") ||
		!strings.Contains(entry.Details, "rules=0 transactions=0 deleted_bookings=0") ||
		!strings.Contains(entry.Details, "documents=0 ocr_texts=0 settings=0") {
		t.Errorf("details = %q, want zero imports", entry.Details)
	}
	if report.TotalPresent() != 31 {
		t.Errorf("total present = %d, want 31", report.TotalPresent())
	}
	for _, forbidden := range []string{
		"Giro",
		"Fixture Bank",
		"Cash box",
		"Household",
		"Food",
		"Donations",
		"Own transfers",
		"REWE",
		"Notary",
		"Kassenbon",
		"Gehalt",
		"DE02120300000000202051",
		"receipt.pdf",
		"fixture-user",
	} {
		if strings.Contains(entry.Details, forbidden) {
			t.Errorf("audit details leaked %s: %s", forbidden, entry.Details)
		}
	}
}

// TestTheSummaryNamesPresentRowsAndNothingNewPerLanguage checks the present
// line and the "no new data" line in all three languages, in their singular
// and plural forms.
func TestTheSummaryNamesPresentRowsAndNothingNewPerLanguage(t *testing.T) {
	nothingNew := FinDeskImportReport{
		Transactions: ImportCounts{Present: 120},
	}
	tests := []struct {
		language i18n.Language
		plural   string
		singular string
	}{
		{
			i18n.En,
			"No new data since the last import\n" +
				"120 entries were already in Finglass and left unchanged",
			"No new data since the last import\n" +
				"1 entry was already in Finglass and left unchanged",
		},
		{
			i18n.De,
			"Keine neuen Daten seit dem letzten Import\n" +
				"120 Einträge waren schon in Finglass und blieben unverändert",
			"Keine neuen Daten seit dem letzten Import\n" +
				"1 Eintrag war schon in Finglass und blieb unverändert",
		},
		{
			i18n.Fr,
			"Aucune nouvelle donnée depuis la dernière importation\n" +
				"120 éléments étaient déjà dans Finglass et sont restés inchangés",
			"Aucune nouvelle donnée depuis la dernière importation\n" +
				"1 élément était déjà dans Finglass et est resté inchangé",
		},
	}
	for _, test := range tests {
		if got := nothingNew.Summary(test.language); got != test.plural {
			t.Errorf("%s summary = %q, want %q", test.language.Code(), got, test.plural)
		}
		singular := FinDeskImportReport{Transactions: ImportCounts{Present: 1}}
		if got := singular.Summary(test.language); got != test.singular {
			t.Errorf("%s singular summary = %q, want %q", test.language.Code(), got, test.singular)
		}
	}

	// With imports and present rows, the counts come first and the present
	// line last.
	mixed := FinDeskImportReport{
		Accounts:     ImportCounts{Imported: 2},
		Transactions: ImportCounts{Present: 3},
	}
	want := "2 accounts\n3 entries were already in Finglass and left unchanged"
	if got := mixed.Summary(i18n.En); got != want {
		t.Errorf("English summary = %q, want %q", got, want)
	}
}

// TestADifferentHashForTheSameBookingIsMatchedByDateAndAmount simulates what
// happens when Finglass's own sync stored the same real booking with a
// different hash than FinDesk (its hash inputs can differ): the second import
// inserts nothing, and the booking counts as matched by date and amount.
func TestADifferentHashForTheSameBookingIsMatchedByDateAndAmount(t *testing.T) {
	kdftest.RealKDF(t)

	fixture := importedFixture(t)
	database := fixture.db

	err := database.WithConn(context.Background(), func(ctx context.Context, conn *sql.Conn) error {
		_, err := conn.ExecContext(
			ctx,
			"UPDATE transactions SET import_hash = 'h-finglass-own' WHERE id = 1",
		)
		return err
	})
	if err != nil {
		t.Fatalf("change the stored hash: %v", err)
	}

	report, err := importInto(t, database, fixture.documentsDir, fixture.sourceDir)
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if !report.Incremental {
		t.Fatal("the import ran the full path")
	}
	if report.Transactions.Imported != 0 {
		t.Errorf("transactions imported = %d, want 0", report.Transactions.Imported)
	}
	if report.TransactionsMatchedByDateAndAmount != 1 {
		t.Errorf("transactions matched by date and amount = %d, want 1",
			report.TransactionsMatchedByDateAndAmount)
	}
	if report.Transactions.Present != 8 {
		t.Errorf("transactions present = %d, want 8 (seven by hash, one by date and amount)",
			report.Transactions.Present)
	}
	if got := scalarInt64(t, database, "SELECT count(*) FROM transactions"); got != 8 {
		t.Errorf("transactions = %d, want 8 (nothing duplicated)", got)
	}
	if got := scalarInt64(
		t,
		database,
		"SELECT count(*) FROM transactions WHERE account_id = 1 AND booking_date = '2026-10-01' "+
			"AND amount_minor = -10",
	); got != 1 {
		t.Errorf("same booking stored %d times, want 1", got)
	}
	// The Finglass row keeps its own hash: nothing existing is updated.
	if got := scalarInt64(
		t,
		database,
		"SELECT count(*) FROM transactions WHERE import_hash = 'h-finglass-own'",
	); got != 1 {
		t.Errorf("rows with the changed hash = %d, want 1", got)
	}
	// The audit entry counts the fallback matches.
	entries, err := audit.Recent(context.Background(), database, 100)
	if err != nil {
		t.Fatalf("Recent: %v", err)
	}
	if len(entries) == 0 {
		t.Fatal("no audit entries")
	}
	if !strings.Contains(entries[0].Details, "date_amount_matches=1") {
		t.Errorf("audit details = %q, want date_amount_matches=1", entries[0].Details)
	}
}

// TestASameDateSameAmountBookingOnAnotherAccountIsInserted seeds a Finglass
// booking no FinDesk hash matches (so it is free for the fallback pass) and
// adds a FinDesk booking with the same date and amount on another account:
// the fallback key includes the account, so the booking is inserted, not
// paired with the free booking.
func TestASameDateSameAmountBookingOnAnotherAccountIsInserted(t *testing.T) {
	kdftest.RealKDF(t)

	fixture := importedFixture(t)
	database := fixture.db

	err := database.WithConn(context.Background(), func(ctx context.Context, conn *sql.Conn) error {
		_, err := conn.ExecContext(
			ctx,
			`INSERT INTO transactions (account_id, booking_date, amount_minor, currency, import_hash, created_at)
			 VALUES (1, '2026-10-01', -10, 'EUR', 'h-finglass-own-cross', '2026-10-01T10:00:00+01:00')`,
		)
		return err
	})
	if err != nil {
		t.Fatalf("seed a free Finglass booking: %v", err)
	}

	execOnSource(t, fixture.sourceDir,
		`INSERT INTO transactions (id, account_id, date, amount, currency, partner_name, purpose,
		     hash, created_at, is_new)
		 VALUES (11, 3, '2026-10-01', -0.10, 'EUR', 'Loan shop', 'same date and amount, other account',
		     'h-other-account', '2026-10-18 09:30:15.123', 0)`,
	)

	report, err := importInto(t, database, fixture.documentsDir, fixture.sourceDir)
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if report.Transactions.Imported != 1 {
		t.Errorf("transactions imported = %d, want 1", report.Transactions.Imported)
	}
	if report.TransactionsMatchedByDateAndAmount != 0 {
		t.Errorf("transactions matched by date and amount = %d, want 0",
			report.TransactionsMatchedByDateAndAmount)
	}
	if got := scalarInt64(
		t,
		database,
		"SELECT count(*) FROM transactions WHERE import_hash = 'h-other-account' AND account_id = 3",
	); got != 1 {
		t.Errorf("the new booking = %d, want exactly one on account 3", got)
	}
	if got := scalarInt64(
		t,
		database,
		"SELECT count(*) FROM transactions WHERE import_hash = 'h-finglass-own-cross'",
	); got != 1 {
		t.Errorf("the free booking = %d, want 1 (nothing paired with it)", got)
	}
}

// TestOfTwoSameDaySameAmountBookingsExactlyOneIsInserted gives FinDesk two
// identical bookings on one day while Finglass holds only one of them, under
// another hash: the fallback pass pairs the first FinDesk booking with the
// one Finglass row and inserts the second.
func TestOfTwoSameDaySameAmountBookingsExactlyOneIsInserted(t *testing.T) {
	kdftest.RealKDF(t)

	fixture := importedFixture(t)
	database := fixture.db

	// Finglass's sync stored the one booking it has with its own hash.
	err := database.WithConn(context.Background(), func(ctx context.Context, conn *sql.Conn) error {
		_, err := conn.ExecContext(
			ctx,
			"UPDATE transactions SET import_hash = 'h-finglass-own-twin' WHERE id = 1",
		)
		return err
	})
	if err != nil {
		t.Fatalf("change the stored hash: %v", err)
	}
	// FinDesk holds the same booking twice (identical bookings on one day
	// share a hash).
	execOnSource(t, fixture.sourceDir,
		`INSERT INTO transactions (id, account_id, date, amount, currency, partner_name, purpose,
		     hash, created_at, is_new)
		 SELECT 11, account_id, date, amount, currency, partner_name, purpose, hash, created_at, is_new
		 FROM transactions WHERE id = 1`,
	)

	report, err := importInto(t, database, fixture.documentsDir, fixture.sourceDir)
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if report.Transactions.Imported != 1 {
		t.Errorf("transactions imported = %d, want 1", report.Transactions.Imported)
	}
	if report.TransactionsMatchedByDateAndAmount != 1 {
		t.Errorf("transactions matched by date and amount = %d, want 1",
			report.TransactionsMatchedByDateAndAmount)
	}
	if report.Transactions.Present != 8 {
		t.Errorf("transactions present = %d, want 8 (seven by hash, one by date and amount)",
			report.Transactions.Present)
	}
	if got := scalarInt64(t, database, "SELECT count(*) FROM transactions"); got != 9 {
		t.Errorf("transactions = %d, want 9 (the eight kept plus one inserted)", got)
	}
	if got := scalarInt64(
		t,
		database,
		"SELECT count(*) FROM transactions WHERE account_id = 1 AND booking_date = '2026-10-01' "+
			"AND amount_minor = -10",
	); got != 2 {
		t.Errorf("same-day same-amount bookings = %d, want 2 (the matched one plus the twin)", got)
	}
	if got := scalarInt64(
		t,
		database,
		"SELECT count(*) FROM transactions WHERE import_hash = 'h-finglass-own-twin'",
	); got != 1 {
		t.Errorf("rows with the changed hash = %d, want 1", got)
	}
}

// TestBookingsOfAnAccountInsertedInThisRunNeverMatchByDateAndAmount adds a
// new account whose bookings have the same date and amount as a free Finglass
// booking of another account: the fallback pass never applies to an account
// inserted in this run, so both bookings are inserted.
func TestBookingsOfAnAccountInsertedInThisRunNeverMatchByDateAndAmount(t *testing.T) {
	kdftest.RealKDF(t)

	fixture := importedFixture(t)
	database := fixture.db

	// A Finglass booking no FinDesk hash matches: free for the fallback pass.
	err := database.WithConn(context.Background(), func(ctx context.Context, conn *sql.Conn) error {
		_, err := conn.ExecContext(
			ctx,
			`INSERT INTO transactions (account_id, booking_date, amount_minor, currency, import_hash, created_at)
			 VALUES (1, '2026-10-01', -10, 'EUR', 'h-finglass-own-free', '2026-10-01T10:00:00+01:00')`,
		)
		return err
	})
	if err != nil {
		t.Fatalf("seed a free Finglass booking: %v", err)
	}

	execOnSource(t, fixture.sourceDir,
		`INSERT INTO accounts (id, bank_access_id, iban, balance, currency, account_type, name)
		 VALUES (4, 1, 'DE02120300000000202052', 0.0, 'EUR', 'checking', 'Second checking')`,
		`INSERT INTO transactions (id, account_id, date, amount, currency, partner_name, purpose,
		     hash, created_at, is_new)
		 VALUES (11, 4, '2026-10-01', -0.10, 'EUR', 'New shop', 'new account booking 1',
		     'h-new-account-1', '2026-10-18 09:30:15.123', 0)`,
		`INSERT INTO transactions (id, account_id, date, amount, currency, partner_name, purpose,
		     hash, created_at, is_new)
		 VALUES (12, 4, '2026-10-01', -0.10, 'EUR', 'New shop', 'new account booking 2',
		     'h-new-account-2', '2026-10-18 09:30:15.123', 0)`,
	)

	report, err := importInto(t, database, fixture.documentsDir, fixture.sourceDir)
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if report.Accounts.Imported != 1 {
		t.Errorf("accounts imported = %d, want 1", report.Accounts.Imported)
	}
	if report.Transactions.Imported != 2 {
		t.Errorf("transactions imported = %d, want 2", report.Transactions.Imported)
	}
	if report.TransactionsMatchedByDateAndAmount != 0 {
		t.Errorf("transactions matched by date and amount = %d, want 0",
			report.TransactionsMatchedByDateAndAmount)
	}
	newAccount := scalarInt64(
		t,
		database,
		"SELECT id FROM accounts WHERE iban = 'DE02120300000000202052'",
	)
	if newAccount == 0 {
		t.Fatal("the new account was not inserted")
	}
	if got := scalarInt64(
		t,
		database,
		fmt.Sprintf("SELECT count(*) FROM transactions WHERE account_id = %d", newAccount),
	); got != 2 {
		t.Errorf("bookings on the new account = %d, want 2", got)
	}
	if got := scalarInt64(
		t,
		database,
		"SELECT count(*) FROM transactions WHERE import_hash = 'h-finglass-own-free'",
	); got != 1 {
		t.Errorf("the free booking = %d, want 1 (nothing paired with it)", got)
	}
}

// TestABookingPairedByHashIsNotReusedByTheDateAndAmountMatch has the Finglass
// booking A that the hash pass pairs, and the FinDesk booking B with the same
// date and amount but another hash: A stays with its hash pair, so B is
// inserted instead of reusing A.
func TestABookingPairedByHashIsNotReusedByTheDateAndAmountMatch(t *testing.T) {
	kdftest.RealKDF(t)

	fixture := importedFixture(t)
	database := fixture.db

	execOnSource(t, fixture.sourceDir,
		`INSERT INTO transactions (id, account_id, date, amount, currency, partner_name, purpose,
		     hash, created_at, is_new)
		 VALUES (11, 1, '2026-10-01', -0.10, 'EUR', 'REWE Markt', 'same day same amount',
		     'h-second-shop', '2026-10-18 09:30:15.123', 0)`,
	)

	report, err := importInto(t, database, fixture.documentsDir, fixture.sourceDir)
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if report.Transactions.Imported != 1 {
		t.Errorf("transactions imported = %d, want 1", report.Transactions.Imported)
	}
	if report.TransactionsMatchedByDateAndAmount != 0 {
		t.Errorf("transactions matched by date and amount = %d, want 0",
			report.TransactionsMatchedByDateAndAmount)
	}
	if got := scalarInt64(t, database, "SELECT count(*) FROM transactions"); got != 9 {
		t.Errorf("transactions = %d, want 9", got)
	}
	// A is still there exactly once, and B arrived as its own row.
	if got := scalarInt64(
		t,
		database,
		"SELECT count(*) FROM transactions WHERE account_id = 1 AND booking_date = '2026-10-01' "+
			"AND amount_minor = -10",
	); got != 2 {
		t.Errorf("same-day same-amount bookings = %d, want 2 (A and B)", got)
	}
}
