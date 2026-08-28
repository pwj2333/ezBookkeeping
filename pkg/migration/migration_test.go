package migration

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "github.com/mattn/go-sqlite3"
	"github.com/mayswind/ezbookkeeping/pkg/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"xorm.io/xorm"
)

func TestMigrateSQLiteIsIdempotentAndBacksUp(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "ezbookkeeping.db")
	engine, err := xorm.NewEngine("sqlite3", dbPath)
	require.NoError(t, err)
	if err := engine.Ping(); err != nil && strings.Contains(err.Error(), "CGO_ENABLED=0") {
		t.Skip("sqlite driver requires CGO in this environment")
	}
	require.NoError(t, engine.Sync2(new(models.User), new(models.Account), new(models.TransactionCategory), new(models.Transaction)))
	_, err = engine.Insert(&models.User{Uid: 1, Username: "alice", Email: "alice@example.com", Nickname: "Alice", Password: "p", Salt: "s", DefaultCurrency: "CNY"})
	require.NoError(t, err)
	_, err = engine.Insert(&models.Account{AccountId: 10, Uid: 1, Name: "现金", Currency: "CNY", Category: models.ACCOUNT_CATEGORY_CASH})
	require.NoError(t, err)
	_, err = engine.Insert(&models.TransactionCategory{CategoryId: 20, Uid: 1, Name: "办公费", Type: models.CATEGORY_TYPE_EXPENSE})
	require.NoError(t, err)
	_, err = engine.Insert(&models.Transaction{TransactionId: 30, Uid: 1, Type: models.TRANSACTION_DB_TYPE_EXPENSE, CategoryId: 20, AccountId: 10, TransactionTime: 1, Amount: 123})
	require.NoError(t, err)
	_, err = engine.Exec("PRAGMA user_version = 7")
	require.NoError(t, err)
	require.NoError(t, engine.Close())

	first, err := MigrateSQLite(dbPath, Options{BackupDir: dir})
	require.NoError(t, err)
	assert.Equal(t, 1, first.UsersMigrated)
	assert.Equal(t, 1, first.TransactionsMigrated)
	assert.NotEmpty(t, first.BackupPath)
	assert.Equal(t, int64(7), first.SourceDatabaseVersion)
	assert.Equal(t, migrationTargetVersion, first.TargetDatabaseVersion)
	assert.NotEmpty(t, first.BatchID)

	second, err := MigrateSQLite(dbPath, Options{BackupDir: dir})
	require.NoError(t, err)
	assert.Equal(t, 0, second.UsersMigrated)
	assert.Equal(t, 0, second.TransactionsMigrated)

	engine, err = xorm.NewEngine("sqlite3", dbPath)
	require.NoError(t, err)
	defer engine.Close()
	var run migrationRun
	found, err := engine.Where("batch_id = ?", first.BatchID).Get(&run)
	require.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, int64(7), run.SourceDatabaseVersion)
	assert.Equal(t, migrationTargetVersion, run.TargetDatabaseVersion)
	assert.Equal(t, "completed", run.Status)
	assert.Equal(t, 1, countRows(t, engine, new(models.Enterprise)))
	assert.Equal(t, 1, countRows(t, engine, new(models.Book)))
	assert.Equal(t, 1, countRows(t, engine, new(models.EnterpriseMember)))
	assert.Equal(t, 2, countRows(t, engine, new(models.AccountingSubject)))
	assert.Equal(t, 1, countRows(t, engine, new(models.Voucher)))
	var voucher models.Voucher
	found, err = engine.Where("voucher_no = ?", "LEGACY-30").Get(&voucher)
	require.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, int64(30), voucher.SourceExpenseDocumentId)
	lines := make([]models.VoucherLine, 0)
	require.NoError(t, engine.Where("voucher_id = ?", voucher.VoucherId).Find(&lines))
	assert.Len(t, lines, 2)
}

func TestMigrateSQLiteRollsBackTargetRowsWhenSourceRowFails(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "ezbookkeeping.db")
	engine, err := xorm.NewEngine("sqlite3", dbPath)
	require.NoError(t, err)
	if err := engine.Ping(); err != nil && strings.Contains(err.Error(), "CGO_ENABLED=0") {
		t.Skip("sqlite driver requires CGO in this environment")
	}
	require.NoError(t, engine.Sync2(new(models.User), new(models.Account), new(models.Transaction)))
	_, err = engine.Insert(
		&models.User{Uid: 2, Username: "rollback", Email: "rollback@example.com", Password: "p", Salt: "s", DefaultCurrency: "CNY"},
		&models.Account{AccountId: 21, Uid: 2, Name: "Cash", Currency: "CNY", Category: models.ACCOUNT_CATEGORY_CASH},
		&models.Transaction{TransactionId: 31, Uid: 2, Type: models.TRANSACTION_DB_TYPE_EXPENSE, CategoryId: 999, AccountId: 21, TransactionTime: 1, Amount: 50},
	)
	require.NoError(t, err)
	require.NoError(t, engine.Close())

	result, err := MigrateSQLite(dbPath, Options{BackupDir: dir})
	require.Error(t, err)
	require.NotNil(t, result)
	assert.Equal(t, migrationTargetVersion, result.TargetDatabaseVersion)
	assert.NotEmpty(t, result.BatchID)
	assert.Equal(t, 0, result.UsersMigrated)
	assert.NotEmpty(t, result.ErrorReportPath)
	assert.Len(t, result.Errors, 1)
	assert.Equal(t, int64(31), result.Errors[0].SourceID)

	engine, err = xorm.NewEngine("sqlite3", dbPath)
	require.NoError(t, err)
	defer engine.Close()
	var run migrationRun
	found, err := engine.Where("batch_id = ?", result.BatchID).Get(&run)
	require.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, "failed", run.Status)
	assert.Equal(t, 0, countRows(t, engine, new(models.Enterprise)))
	assert.Equal(t, 0, countRows(t, engine, new(models.Voucher)))
	data, readErr := os.ReadFile(result.ErrorReportPath)
	require.NoError(t, readErr)
	assert.Contains(t, string(data), "31")
}

func countRows(t *testing.T, engine *xorm.Engine, bean interface{}) int {
	count, err := engine.Count(bean)
	require.NoError(t, err)
	return int(count)
}

func TestBackupDatabaseCopiesFile(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "source.db")
	require.NoError(t, os.WriteFile(source, []byte("sqlite-test"), 0o600))
	backup, err := backupDatabase(source, filepath.Join(dir, "backups"))
	require.NoError(t, err)
	data, err := os.ReadFile(backup)
	require.NoError(t, err)
	assert.Equal(t, []byte("sqlite-test"), data)
}

func TestAbsoluteAmount(t *testing.T) {
	value, err := absoluteAmount(-42)
	require.NoError(t, err)
	assert.Equal(t, int64(42), value)
	_, err = absoluteAmount(-1 << 63)
	assert.Error(t, err)
}

func TestWriteErrorReport(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "errors.json")
	result := &Result{Errors: []RowError{{SourceTable: "transaction", SourceID: 7, Message: "bad amount"}}}
	assert.Equal(t, path, writeErrorReport(result, path, ""))
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	var rows []RowError
	require.NoError(t, json.Unmarshal(data, &rows))
	assert.Equal(t, result.Errors, rows)
}

func TestTransactionLines(t *testing.T) {
	lines, err := transactionLines(models.Transaction{Type: models.TRANSACTION_DB_TYPE_TRANSFER_OUT}, 1, 25, 10, 0, 11)
	require.NoError(t, err)
	require.Len(t, lines, 2)
	assert.Equal(t, int64(11), lines[0].SubjectId)
	assert.Equal(t, int64(25), lines[0].DebitAmount)
	assert.Equal(t, int64(10), lines[1].SubjectId)
	assert.Equal(t, int64(25), lines[1].CreditAmount)
}
