package api

import (
	"encoding/csv"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mayswind/ezbookkeeping/pkg/core"
	"github.com/mayswind/ezbookkeeping/pkg/datastore"
	"github.com/mayswind/ezbookkeeping/pkg/errs"
	"github.com/mayswind/ezbookkeeping/pkg/models"
	"github.com/mayswind/ezbookkeeping/pkg/settings"
)

func TestParseReportDateUsesUTCDayBounds(t *testing.T) {
	start, err := parseReportDate("2026-08-28", false)
	if err != nil || !start.Equal(time.Date(2026, 8, 28, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("unexpected start: %v %v", start, err)
	}
	end, err := parseReportDate("2026-08-28", true)
	if err != nil || !end.Equal(time.Date(2026, 8, 28, 23, 59, 59, 999999999, time.UTC)) {
		t.Fatalf("unexpected end: %v %v", end, err)
	}
}

func TestParseReportDateRejectsInvalidInput(t *testing.T) {
	if _, err := parseReportDate("28/08/2026", false); err == nil {
		t.Fatal("expected invalid report date")
	}
}

func TestReportsApiScopesPostedVoucherLinesAndRejectsUnauthorizedScope(t *testing.T) {
	setupReportsStore(t)
	ctx := newReportContext("enterprise_id=1&book_id=10&from=2026-01-01&to=2026-01-31", 7)

	response, apiErr := Reports.ReportQueryHandler(ctx)
	require.Nil(t, apiErr)
	report := response.(*ReportResponse)
	assert.Len(t, report.Entries, 2)
	assert.Equal(t, int64(500), report.IncomeExpense.Expense)
	assert.Len(t, report.SubjectBalances, 2)

	ctx = newReportContext("enterprise_id=2&book_id=20", 7)
	_, apiErr = Reports.ReportQueryHandler(ctx)
	require.NotNil(t, apiErr)
	assert.Equal(t, errs.ErrUnauthorizedAccess.Code(), apiErr.Code())

	ctx = newReportContext("enterprise_id=1&book_id=11", 7)
	_, apiErr = Reports.ReportQueryHandler(ctx)
	require.NotNil(t, apiErr)
	assert.Equal(t, errs.ErrUnauthorizedAccess.Code(), apiErr.Code())
}

func TestReportsApiCSVMatchesFilteredRowsAndAuditsExport(t *testing.T) {
	store := setupReportsStore(t)
	ctx := newReportContext("enterprise_id=1&book_id=10&department_id=7", 7)

	body, _, apiErr := Reports.ReportExportCSVHandler(ctx)
	require.Nil(t, apiErr)
	rows, err := csv.NewReader(strings.NewReader(string(body))).ReadAll()
	require.NoError(t, err)
	assert.Len(t, rows, 2)
	assert.Equal(t, "500", rows[1][8])
	assert.Equal(t, "0", rows[1][9])

	logs, err := store.Choose(1).NewSession(core.NewNullContext()).Where("enterprise_id = ? AND book_id = ?", 1, 10).FindAndCount(&[]models.AuditLog{})
	require.NoError(t, err)
	assert.Equal(t, int64(1), logs)
}

func setupReportsStore(t *testing.T) *datastore.DataStore {
	t.Helper()
	path := t.TempDir() + string(os.PathSeparator) + "reports.db"
	config := &settings.Config{DatabaseConfig: &settings.DatabaseConfig{DatabaseType: settings.Sqlite3DbType, DatabasePath: path, MaxIdleConnection: 1, MaxOpenConnection: 1}}
	if err := datastore.InitializeDataStore(config); err != nil {
		if strings.Contains(err.Error(), "requires cgo") {
			t.Skip("sqlite integration tests require CGO_ENABLED=1")
		}
		require.NoError(t, err)
	}
	store := datastore.Container.UserStore
	if err := store.SyncStructs(new(models.Enterprise), new(models.Book), new(models.EnterpriseMember), new(models.Voucher), new(models.VoucherLine), new(models.AccountingSubject), new(models.AuditLog)); err != nil {
		if strings.Contains(err.Error(), "requires cgo") {
			t.Skip("sqlite integration tests require CGO_ENABLED=1")
		}
		require.NoError(t, err)
	}
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC).Unix()
	sess := store.Choose(1).NewSession(core.NewNullContext())
	_, err := sess.Insert(
		&models.Enterprise{EnterpriseId: 1, Name: "One", Code: "one", OwnerUid: 7, Status: models.ENTERPRISE_STATUS_ACTIVE},
		&models.Book{BookId: 10, EnterpriseId: 1, Name: "Main", Currency: "CNY", FiscalYearStartMonth: 1, AccountingStandard: "CAS", Status: models.BOOK_STATUS_ACTIVE},
		&models.EnterpriseMember{EnterpriseMemberId: 1, EnterpriseId: 1, Uid: 7, Role: "owner", Status: models.ENTERPRISE_MEMBER_STATUS_ACTIVE, JoinedUnixTime: now},
		&models.AccountingSubject{SubjectId: 100, BookId: 10, Code: "6601", Name: "Expense", Direction: models.SUBJECT_DIRECTION_DEBIT, Class: models.SUBJECT_CLASS_EXPENSE, IsLeaf: true, AllowPosting: true, Status: models.ACCOUNTING_SUBJECT_STATUS_ACTIVE},
		&models.AccountingSubject{SubjectId: 200, BookId: 10, Code: "1001", Name: "Cash", Direction: models.SUBJECT_DIRECTION_CREDIT, Class: models.SUBJECT_CLASS_ASSET, IsLeaf: true, AllowPosting: true, Status: models.ACCOUNTING_SUBJECT_STATUS_ACTIVE},
		&models.Voucher{VoucherId: 1, EnterpriseId: 1, BookId: 10, VoucherNo: "V1", CreatedByUid: 7, PostedByUid: 7, PostedUnixTime: now, Status: models.VOUCHER_STATUS_POSTED},
		&models.VoucherLine{VoucherLineId: 1, VoucherId: 1, BookId: 10, SubjectId: 100, DepartmentId: 7, ProjectId: 9, Summary: "Office", DebitAmount: 500},
		&models.VoucherLine{VoucherLineId: 2, VoucherId: 1, BookId: 10, SubjectId: 200, Summary: "Payment", CreditAmount: 500},
		&models.Voucher{VoucherId: 2, EnterpriseId: 1, BookId: 10, VoucherNo: "V2", CreatedByUid: 7, PostedUnixTime: now, Status: models.VOUCHER_STATUS_DRAFT},
		&models.Voucher{VoucherId: 3, EnterpriseId: 1, BookId: 10, VoucherNo: "V3", CreatedByUid: 7, PostedUnixTime: now, Status: models.VOUCHER_STATUS_POSTED, Deleted: true},
	)
	require.NoError(t, err)
	return store
}

func newReportContext(rawQuery string, uid int64) *core.WebContext {
	gin.SetMode(gin.TestMode)
	ginContext, _ := gin.CreateTestContext(httptest.NewRecorder())
	ginContext.Request = httptest.NewRequest("GET", "/reports?"+url.QueryEscape(rawQuery), nil)
	query, _ := url.ParseQuery(rawQuery)
	ginContext.Request.URL.RawQuery = query.Encode()
	ctx := core.WrapWebContext(ginContext, nil)
	ctx.SetTokenClaims(&core.UserTokenClaims{Uid: uid})
	return ctx
}
