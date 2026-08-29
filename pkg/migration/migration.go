// Package migration contains one-shot migrations for legacy ezBookkeeping data.
package migration

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	_ "github.com/mattn/go-sqlite3"
	"github.com/mayswind/ezbookkeeping/pkg/models"
	"xorm.io/xorm"
)

// Options controls a SQLite migration.
type Options struct {
	BackupDir       string
	ErrorReportPath string
}

const migrationTargetVersion = "enterprise-accounting-v1"

// RowError identifies a source row that could not be migrated.
type RowError struct {
	SourceTable string `json:"sourceTable"`
	SourceID    int64  `json:"sourceId"`
	Message     string `json:"message"`
}

// Result summarizes a migration run. Counts only include rows created by this run.
type Result struct {
	BackupPath            string     `json:"backupPath"`
	ErrorReportPath       string     `json:"errorReportPath,omitempty"`
	SourceDatabaseVersion int64      `json:"sourceDatabaseVersion"`
	TargetDatabaseVersion string     `json:"targetDatabaseVersion"`
	BatchID               string     `json:"batchId"`
	UsersMigrated         int        `json:"usersMigrated"`
	AccountsMigrated      int        `json:"accountsMigrated"`
	CategoriesMigrated    int        `json:"categoriesMigrated"`
	TransactionsMigrated  int        `json:"transactionsMigrated"`
	Errors                []RowError `json:"errors,omitempty"`
}

type marker struct {
	SourceTable string `xorm:"PK VARCHAR(32)"`
	SourceID    int64  `xorm:"PK"`
	TargetID    int64  `xorm:"NOT NULL"`
}

func (marker) TableName() string { return "migration_marker" }

type migrationRun struct {
	BatchID               string `xorm:"pk VARCHAR(64)"`
	SourceDatabaseVersion int64  `xorm:"NOT NULL"`
	TargetDatabaseVersion string `xorm:"VARCHAR(64) NOT NULL"`
	Status                string `xorm:"VARCHAR(16) NOT NULL"`
	StartedUnixTime       int64  `xorm:"NOT NULL"`
	FinishedUnixTime      int64  `xorm:"NOT NULL"`
}

func (migrationRun) TableName() string { return "migration_run" }

// MigrateSQLite migrates the legacy per-user data in path. A backup is created
// before the database is opened; all data changes then run in one transaction.
func MigrateSQLite(path string, options Options) (*Result, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("sqlite database path is required")
	}
	if _, err := os.Stat(path); err != nil {
		return nil, fmt.Errorf("stat sqlite database: %w", err)
	}
	backupPath, err := backupDatabase(path, options.BackupDir)
	if err != nil {
		return nil, err
	}
	result := &Result{BackupPath: backupPath, TargetDatabaseVersion: migrationTargetVersion}

	engine, err := xorm.NewEngine("sqlite3", path)
	if err != nil {
		return result, err
	}
	defer engine.Close()
	if err = engine.Sync2(new(models.Enterprise), new(models.Book), new(models.EnterpriseMember), new(models.AccountingSubject), new(models.Voucher), new(models.VoucherLine), new(migrationRun)); err != nil {
		return result, fmt.Errorf("sync migration tables: %w", err)
	}
	if _, err = engine.Exec(`CREATE TABLE IF NOT EXISTS migration_marker (source_table VARCHAR(32) NOT NULL, source_id INTEGER NOT NULL, target_id INTEGER NOT NULL, PRIMARY KEY (source_table, source_id))`); err != nil {
		return result, fmt.Errorf("create migration marker table: %w", err)
	}
	sourceVersion, err := sqliteUserVersion(engine)
	if err != nil {
		return result, fmt.Errorf("read sqlite user version: %w", err)
	}
	result.SourceDatabaseVersion = sourceVersion
	batchID, err := newBatchID()
	if err != nil {
		return result, fmt.Errorf("generate migration batch id: %w", err)
	}
	result.BatchID = batchID
	started := time.Now().UTC().Unix()
	if _, err = engine.Insert(&migrationRun{BatchID: batchID, SourceDatabaseVersion: sourceVersion, TargetDatabaseVersion: migrationTargetVersion, Status: "started", StartedUnixTime: started}); err != nil {
		return result, fmt.Errorf("record migration run: %w", err)
	}

	sess := engine.NewSession()
	defer sess.Close()
	if err = sess.Begin(); err != nil {
		return result, err
	}
	if err = migrateRows(sess, result); err != nil {
		_ = sess.Rollback()
		finishMigrationRun(engine, batchID, "failed")
		result.ErrorReportPath = writeErrorReport(result, options.ErrorReportPath, backupPath)
		return result, err
	}
	if err = sess.Commit(); err != nil {
		finishMigrationRun(engine, batchID, "failed")
		result.ErrorReportPath = writeErrorReport(result, options.ErrorReportPath, backupPath)
		return result, err
	}
	finishMigrationRun(engine, batchID, "completed")
	return result, nil
}

func sqliteUserVersion(engine *xorm.Engine) (int64, error) {
	sess := engine.NewSession()
	defer sess.Close()
	rows, err := sess.SQL("PRAGMA user_version").QueryString()
	if err != nil {
		return 0, err
	}
	if len(rows) != 1 {
		return 0, fmt.Errorf("expected one user_version row, got %d", len(rows))
	}
	version, err := strconv.ParseInt(rows[0]["user_version"], 10, 64)
	if err != nil {
		return 0, fmt.Errorf("parse user_version: %w", err)
	}
	return version, nil
}

func newBatchID() (string, error) {
	bytes := make([]byte, 16)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	return hex.EncodeToString(bytes), nil
}

func finishMigrationRun(engine *xorm.Engine, batchID, status string) {
	_, _ = engine.Exec("UPDATE migration_run SET status = ?, finished_unix_time = ? WHERE batch_id = ?", status, time.Now().UTC().Unix(), batchID)
}

func migrateRows(sess *xorm.Session, result *Result) error {
	users := make([]models.User, 0)
	if err := sess.Where("deleted = ?", false).Find(&users); err != nil {
		return fmt.Errorf("read users: %w", err)
	}
	for i := range users {
		user := &users[i]
		if marked, err := isMarked(sess, "user", user.Uid); err != nil {
			return err
		} else if marked {
			continue
		}
		enterprise, book, err := ensureUserScope(sess, user)
		if err != nil {
			return rowFailure(result, "user", user.Uid, err)
		}
		if err = ensureMember(sess, enterprise.EnterpriseId, user.Uid); err != nil {
			return rowFailure(result, "user", user.Uid, err)
		}
		if err = mark(sess, "user", user.Uid, enterprise.EnterpriseId); err != nil {
			return err
		}
		result.UsersMigrated++
		if err = migrateAccounts(sess, user.Uid, book.BookId, result); err != nil {
			return err
		}
		if err = migrateCategories(sess, user.Uid, book.BookId, result); err != nil {
			return err
		}
		if err = migrateTransactions(sess, user.Uid, enterprise.EnterpriseId, book.BookId, result); err != nil {
			return err
		}
	}
	return nil
}

func ensureUserScope(sess *xorm.Session, user *models.User) (*models.Enterprise, *models.Book, error) {
	code := "LEGACY-" + strconv.FormatInt(user.Uid, 10)
	enterprise := &models.Enterprise{}
	if ok, err := sess.Where("code = ?", code).Get(enterprise); err != nil {
		return nil, nil, err
	} else if !ok {
		enterprise = &models.Enterprise{Name: legacyName(user), Code: code, OwnerUid: user.Uid, Status: models.ENTERPRISE_STATUS_ACTIVE}
		if _, err = sess.Insert(enterprise); err != nil {
			return nil, nil, err
		}
	}
	book := &models.Book{}
	if ok, err := sess.Where("enterprise_id = ? AND name = ?", enterprise.EnterpriseId, "Default Book").Get(book); err != nil {
		return nil, nil, err
	} else if !ok {
		currency := user.DefaultCurrency
		if currency == "" {
			currency = "CNY"
		}
		book = &models.Book{EnterpriseId: enterprise.EnterpriseId, Name: "Default Book", Currency: currency, FiscalYearStartMonth: 1, AccountingStandard: "Enterprise Accounting Standard", Status: models.BOOK_STATUS_ACTIVE}
		if _, err = sess.Insert(book); err != nil {
			return nil, nil, err
		}
	}
	return enterprise, book, nil
}

func legacyName(user *models.User) string {
	if strings.TrimSpace(user.Nickname) != "" {
		return user.Nickname + " Enterprise"
	}
	return user.Username + " Enterprise"
}

func ensureMember(sess *xorm.Session, enterpriseID, uid int64) error {
	member := &models.EnterpriseMember{}
	if ok, err := sess.Where("enterprise_id = ? AND uid = ?", enterpriseID, uid).Get(member); err != nil {
		return err
	} else if !ok {
		_, err = sess.Insert(&models.EnterpriseMember{EnterpriseId: enterpriseID, Uid: uid, Role: "owner", Status: models.ENTERPRISE_MEMBER_STATUS_ACTIVE, JoinedUnixTime: time.Now().Unix()})
		return err
	}
	return nil
}

func migrateAccounts(sess *xorm.Session, uid, bookID int64, result *Result) error {
	accounts := make([]models.Account, 0)
	if err := sess.Where("uid = ?", uid).Find(&accounts); err != nil {
		return fmt.Errorf("read accounts for user %d: %w", uid, err)
	}
	for _, account := range accounts {
		if marked, err := isMarked(sess, "account", account.AccountId); err != nil {
			return err
		} else if marked {
			continue
		}
		code := fmt.Sprintf("LEGACY-A-%d", account.AccountId)
		subject := &models.AccountingSubject{}
		if ok, err := sess.Where("book_id = ? AND code = ?", bookID, code).Get(subject); err != nil {
			return rowFailure(result, "account", account.AccountId, err)
		} else if !ok {
			subject = &models.AccountingSubject{BookId: bookID, Code: code, Name: account.Name, Direction: models.SUBJECT_DIRECTION_BOTH, Class: models.SUBJECT_CLASS_ASSET, IsLeaf: true, AllowPosting: !account.Deleted, Status: models.ACCOUNTING_SUBJECT_STATUS_ACTIVE, Builtin: false, Deleted: account.Deleted, DeletedUnixTime: account.DeletedUnixTime}
			if _, err = sess.Insert(subject); err != nil {
				return rowFailure(result, "account", account.AccountId, err)
			}
		}
		if err := mark(sess, "account", account.AccountId, subject.SubjectId); err != nil {
			return err
		}
		result.AccountsMigrated++
	}
	return nil
}

func migrateCategories(sess *xorm.Session, uid, bookID int64, result *Result) error {
	categories := make([]models.TransactionCategory, 0)
	if err := sess.Where("uid = ?", uid).Find(&categories); err != nil {
		return fmt.Errorf("read categories for user %d: %w", uid, err)
	}
	for _, category := range categories {
		if marked, err := isMarked(sess, "category", category.CategoryId); err != nil {
			return err
		} else if marked {
			continue
		}
		code := fmt.Sprintf("LEGACY-C-%d", category.CategoryId)
		subject := &models.AccountingSubject{}
		if ok, err := sess.Where("book_id = ? AND code = ?", bookID, code).Get(subject); err != nil {
			return rowFailure(result, "category", category.CategoryId, err)
		} else if !ok {
			direction := models.SUBJECT_DIRECTION_CREDIT
			if category.Type == models.CATEGORY_TYPE_EXPENSE {
				direction = models.SUBJECT_DIRECTION_DEBIT
			}
			class := models.SUBJECT_CLASS_INCOME
			if category.Type == models.CATEGORY_TYPE_EXPENSE {
				class = models.SUBJECT_CLASS_EXPENSE
			}
			subject = &models.AccountingSubject{BookId: bookID, Code: code, Name: category.Name, Direction: direction, Class: class, IsLeaf: true, AllowPosting: !category.Deleted, Status: models.ACCOUNTING_SUBJECT_STATUS_ACTIVE, Deleted: category.Deleted, DeletedUnixTime: category.DeletedUnixTime}
			if _, err = sess.Insert(subject); err != nil {
				return rowFailure(result, "category", category.CategoryId, err)
			}
		}
		if err := mark(sess, "category", category.CategoryId, subject.SubjectId); err != nil {
			return err
		}
		result.CategoriesMigrated++
	}
	return nil
}

func migrateTransactions(sess *xorm.Session, uid, enterpriseID, bookID int64, result *Result) error {
	transactions := make([]models.Transaction, 0)
	if err := sess.Where("uid = ? AND deleted = ?", uid, false).Find(&transactions); err != nil {
		return fmt.Errorf("read transactions for user %d: %w", uid, err)
	}
	for _, tx := range transactions {
		if marked, err := isMarked(sess, "transaction", tx.TransactionId); err != nil {
			return err
		} else if marked {
			continue
		}
		amount, err := absoluteAmount(tx.Amount)
		if err != nil || amount == 0 {
			return rowFailure(result, "transaction", tx.TransactionId, errors.New("transaction amount must be non-zero"))
		}
		voucher := &models.Voucher{}
		if ok, err := sess.Where("book_id = ? AND voucher_no = ?", bookID, fmt.Sprintf("LEGACY-%d", tx.TransactionId)).Get(voucher); err != nil {
			return rowFailure(result, "transaction", tx.TransactionId, err)
		} else if !ok {
			voucher = &models.Voucher{EnterpriseId: enterpriseID, BookId: bookID, VoucherNo: fmt.Sprintf("LEGACY-%d", tx.TransactionId), SourceExpenseDocumentId: tx.TransactionId, CreatedByUid: uid, Status: models.VOUCHER_STATUS_POSTED, Version: 1, CreatedUnixTime: tx.CreatedUnixTime, UpdatedUnixTime: tx.UpdatedUnixTime, PostedByUid: uid, PostedUnixTime: tx.TransactionTime}
			if _, err = sess.Insert(voucher); err != nil {
				return rowFailure(result, "transaction", tx.TransactionId, err)
			}
			accountSubjectID, err := subjectID(sess, bookID, fmt.Sprintf("LEGACY-A-%d", tx.AccountId))
			if err != nil {
				return rowFailure(result, "transaction", tx.TransactionId, err)
			}
			categorySubjectID := int64(0)
			if tx.CategoryId > 0 {
				categorySubjectID, err = subjectID(sess, bookID, fmt.Sprintf("LEGACY-C-%d", tx.CategoryId))
				if err != nil {
					return rowFailure(result, "transaction", tx.TransactionId, err)
				}
			} else if tx.Type == models.TRANSACTION_DB_TYPE_MODIFY_BALANCE {
				categorySubjectID, err = ensureBalanceSubject(sess, bookID)
				if err != nil {
					return rowFailure(result, "transaction", tx.TransactionId, err)
				}
			}
			relatedAccountSubjectID := int64(0)
			if tx.RelatedAccountId > 0 {
				relatedAccountSubjectID, err = subjectID(sess, bookID, fmt.Sprintf("LEGACY-A-%d", tx.RelatedAccountId))
				if err != nil {
					return rowFailure(result, "transaction", tx.TransactionId, err)
				}
			}
			lines, err := transactionLines(tx, bookID, amount, accountSubjectID, categorySubjectID, relatedAccountSubjectID)
			if err != nil {
				return rowFailure(result, "transaction", tx.TransactionId, err)
			}
			for _, line := range lines {
				line.VoucherId = voucher.VoucherId
				if _, err = sess.Insert(line); err != nil {
					return rowFailure(result, "transaction", tx.TransactionId, err)
				}
			}
		}
		if err := mark(sess, "transaction", tx.TransactionId, voucher.VoucherId); err != nil {
			return err
		}
		result.TransactionsMigrated++
	}
	return nil
}

func ensureBalanceSubject(sess *xorm.Session, bookID int64) (int64, error) {
	const code = "LEGACY-BALANCE"
	var subject models.AccountingSubject
	if ok, err := sess.Where("book_id = ? AND code = ?", bookID, code).Get(&subject); err != nil {
		return 0, err
	} else if !ok {
		subject = models.AccountingSubject{BookId: bookID, Code: code, Name: "Balance Adjustment", Direction: models.SUBJECT_DIRECTION_BOTH, IsLeaf: true, AllowPosting: true, Status: models.ACCOUNTING_SUBJECT_STATUS_ACTIVE}
		if _, err := sess.Insert(&subject); err != nil {
			return 0, err
		}
	}
	return subject.SubjectId, nil
}

func transactionLines(tx models.Transaction, bookID, amount, accountSubjectID, categorySubjectID, relatedAccountSubjectID int64) ([]*models.VoucherLine, error) {
	line := func(subjectID, debit, credit int64, order int) *models.VoucherLine {
		return &models.VoucherLine{BookId: bookID, SubjectId: subjectID, DebitAmount: debit, CreditAmount: credit, LineOrder: order}
	}
	switch tx.Type {
	case models.TRANSACTION_DB_TYPE_INCOME:
		if categorySubjectID == 0 {
			return nil, errors.New("income transaction category is required")
		}
		return []*models.VoucherLine{line(accountSubjectID, amount, 0, 1), line(categorySubjectID, 0, amount, 2)}, nil
	case models.TRANSACTION_DB_TYPE_EXPENSE:
		if categorySubjectID == 0 {
			return nil, errors.New("expense transaction category is required")
		}
		return []*models.VoucherLine{line(categorySubjectID, amount, 0, 1), line(accountSubjectID, 0, amount, 2)}, nil
	case models.TRANSACTION_DB_TYPE_TRANSFER_OUT:
		if relatedAccountSubjectID == 0 {
			return nil, errors.New("transfer destination account is required")
		}
		return []*models.VoucherLine{line(relatedAccountSubjectID, amount, 0, 1), line(accountSubjectID, 0, amount, 2)}, nil
	case models.TRANSACTION_DB_TYPE_TRANSFER_IN:
		if relatedAccountSubjectID == 0 {
			return nil, errors.New("transfer source account is required")
		}
		return []*models.VoucherLine{line(accountSubjectID, amount, 0, 1), line(relatedAccountSubjectID, 0, amount, 2)}, nil
	case models.TRANSACTION_DB_TYPE_MODIFY_BALANCE:
		if categorySubjectID == 0 {
			return nil, errors.New("balance adjustment category is required")
		}
		if tx.Amount >= 0 {
			return []*models.VoucherLine{line(accountSubjectID, amount, 0, 1), line(categorySubjectID, 0, amount, 2)}, nil
		}
		return []*models.VoucherLine{line(categorySubjectID, amount, 0, 1), line(accountSubjectID, 0, amount, 2)}, nil
	default:
		return nil, fmt.Errorf("unsupported transaction type %d", tx.Type)
	}
}

func subjectID(sess *xorm.Session, bookID int64, code string) (int64, error) {
	var subject models.AccountingSubject
	if ok, err := sess.Where("book_id = ? AND code = ?", bookID, code).Get(&subject); err != nil {
		return 0, err
	} else if !ok {
		return 0, fmt.Errorf("subject %s not found", code)
	}
	return subject.SubjectId, nil
}

func absoluteAmount(amount int64) (int64, error) {
	if amount == -1<<63 {
		return 0, errors.New("transaction amount overflow")
	}
	if amount < 0 {
		return -amount, nil
	}
	return amount, nil
}

func isMarked(sess *xorm.Session, source string, id int64) (bool, error) {
	var found marker
	return sess.Where("source_table = ? AND source_id = ?", source, id).Get(&found)
}

func mark(sess *xorm.Session, source string, sourceID, targetID int64) error {
	_, err := sess.Exec("INSERT OR IGNORE INTO migration_marker (source_table, source_id, target_id) VALUES (?, ?, ?)", source, sourceID, targetID)
	return err
}

func rowFailure(result *Result, table string, id int64, err error) error {
	result.Errors = append(result.Errors, RowError{SourceTable: table, SourceID: id, Message: err.Error()})
	return fmt.Errorf("migrate %s %d: %w", table, id, err)
}

func backupDatabase(path, dir string) (string, error) {
	if dir == "" {
		dir = filepath.Dir(path)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	backup := filepath.Join(dir, filepath.Base(path)+".pre-migration-"+time.Now().UTC().Format("20060102T150405.000000000Z")+".bak")
	src, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer src.Close()
	dst, err := os.OpenFile(backup, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	if _, err = io.Copy(dst, src); err != nil {
		_ = dst.Close()
		_ = os.Remove(backup)
		return "", err
	}
	if err = dst.Close(); err != nil {
		return "", err
	}
	return backup, nil
}

func writeErrorReport(result *Result, requestedPath, backupPath string) string {
	if len(result.Errors) == 0 && requestedPath == "" {
		return ""
	}
	path := requestedPath
	if path == "" {
		path = backupPath + ".errors.json"
	}
	data, err := json.MarshalIndent(result.Errors, "", "  ")
	if err != nil {
		return ""
	}
	if err = os.WriteFile(path, data, 0o600); err != nil {
		return ""
	}
	return path
}
