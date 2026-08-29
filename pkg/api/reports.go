package api

import (
	"bytes"
	"strconv"
	"strings"
	"time"

	"github.com/mayswind/ezbookkeeping/pkg/core"
	"github.com/mayswind/ezbookkeeping/pkg/datastore"
	"github.com/mayswind/ezbookkeeping/pkg/errs"
	"github.com/mayswind/ezbookkeeping/pkg/models"
	"github.com/mayswind/ezbookkeeping/pkg/reports"
	"github.com/mayswind/ezbookkeeping/pkg/settings"
)

type ReportsApi struct{ ApiUsingConfig }

var Reports = &ReportsApi{ApiUsingConfig: ApiUsingConfig{container: settings.Container}}

type reportQuery struct {
	EnterpriseID int64
	BookID       int64
	From         time.Time
	To           time.Time
	SubjectID    int64
	DepartmentID int64
	ProjectID    int64
}

type reportLineRow struct {
	EnterpriseID   int64                   `xorm:"enterprise_id"`
	BookID         int64                   `xorm:"book_id"`
	VoucherID      int64                   `xorm:"voucher_id"`
	SubjectID      int64                   `xorm:"subject_id"`
	DepartmentID   int64                   `xorm:"department_id"`
	ProjectID      int64                   `xorm:"project_id"`
	Summary        string                  `xorm:"summary"`
	Debit          int64                   `xorm:"debit_amount"`
	Credit         int64                   `xorm:"credit_amount"`
	Direction      models.SubjectDirection `xorm:"direction"`
	Class          models.SubjectClass     `xorm:"class"`
	PostedUnixTime int64                   `xorm:"posted_unix_time"`
}

type ReportResponse struct {
	Scope            core.EnterpriseScope     `json:"scope"`
	Entries          []reports.Entry          `json:"entries"`
	SubjectBalances  []reports.SubjectBalance `json:"subject_balances"`
	IncomeExpense    reports.IncomeExpense    `json:"income_expense"`
	DepartmentTotals []reports.DimensionTotal `json:"department_totals"`
	ProjectTotals    []reports.DimensionTotal `json:"project_totals"`
}

func (a *ReportsApi) parseQuery(c *core.WebContext) (reportQuery, *errs.Error) {
	q := reportQuery{}
	var err error
	q.EnterpriseID, err = strconv.ParseInt(c.Query("enterprise_id"), 10, 64)
	if err != nil || q.EnterpriseID <= 0 {
		return q, errs.ErrParameterInvalid
	}
	q.BookID, err = strconv.ParseInt(c.Query("book_id"), 10, 64)
	if err != nil || q.BookID <= 0 {
		return q, errs.ErrParameterInvalid
	}
	for name, target := range map[string]*int64{"subject_id": &q.SubjectID, "department_id": &q.DepartmentID, "project_id": &q.ProjectID} {
		if value := strings.TrimSpace(c.Query(name)); value != "" {
			parsed, parseErr := strconv.ParseInt(value, 10, 64)
			if parseErr != nil || parsed < 0 {
				return q, errs.ErrParameterInvalid
			}
			*target = parsed
		}
	}
	q.From, err = parseReportDate(c.Query("from"), false)
	if err != nil {
		return q, errs.ErrParameterInvalid
	}
	q.To, err = parseReportDate(c.Query("to"), true)
	if err != nil {
		return q, errs.ErrParameterInvalid
	}
	if !q.From.IsZero() && !q.To.IsZero() && q.From.After(q.To) {
		return q, errs.ErrDateRangeInvalid
	}
	return q, nil
}

func parseReportDate(value string, end bool) (time.Time, error) {
	if strings.TrimSpace(value) == "" {
		return time.Time{}, nil
	}
	parsed, err := time.Parse("2006-01-02", value)
	if err != nil {
		return time.Time{}, err
	}
	if end {
		return parsed.Add(24*time.Hour - time.Nanosecond), nil
	}
	return parsed, nil
}

func (a *ReportsApi) load(c *core.WebContext) (*ReportResponse, *errs.Error) {
	q, err := a.parseQuery(c)
	if err != nil {
		return nil, err
	}
	scope := core.EnterpriseScope{EnterpriseId: q.EnterpriseID, BookId: q.BookID}
	store := datastore.Container.UserStore
	if store == nil {
		return nil, errs.ErrOperationFailed
	}
	ok, dbErr := datastore.ValidateEnterpriseScope(store.Choose(scope.EnterpriseId).NewSession(c), c.GetCurrentUid(), scope)
	if dbErr != nil {
		return nil, errs.ErrOperationFailed
	}
	if !ok {
		return nil, errs.ErrUnauthorizedAccess
	}
	rows := make([]reportLineRow, 0)
	sess := store.Choose(scope.EnterpriseId).NewSession(c).
		Table("voucher_line").
		Join("INNER", "voucher", "voucher.voucher_id = voucher_line.voucher_id").
		Join("LEFT", "accounting_subject", "accounting_subject.subject_id = voucher_line.subject_id").
		Select("voucher.enterprise_id, voucher.book_id, voucher_line.voucher_id, voucher_line.subject_id, voucher_line.department_id, voucher_line.project_id, voucher_line.summary, voucher_line.debit_amount, voucher_line.credit_amount, accounting_subject.direction, accounting_subject.class, voucher.posted_unix_time").
		Where("voucher.enterprise_id = ? AND voucher.book_id = ? AND voucher.status = ? AND voucher.deleted = ?", scope.EnterpriseId, scope.BookId, models.VOUCHER_STATUS_POSTED, false)
	if dbErr = sess.Find(&rows); dbErr != nil {
		return nil, errs.ErrOperationFailed
	}
	entries := make([]reports.Entry, 0, len(rows))
	for _, row := range rows {
		entry := reports.Entry{EnterpriseID: row.EnterpriseID, BookID: row.BookID, Posted: true, Date: time.Unix(row.PostedUnixTime, 0).UTC(), VoucherID: row.VoucherID, SubjectID: row.SubjectID, DepartmentID: row.DepartmentID, ProjectID: row.ProjectID, Description: row.Summary, Debit: row.Debit, Credit: row.Credit}
		if row.Class == models.SUBJECT_CLASS_EXPENSE {
			entry.Category = "expense"
		} else if row.Class == models.SUBJECT_CLASS_INCOME {
			entry.Category = "income"
		}
		entries = append(entries, entry)
	}
	reportScope := reports.Scope{EnterpriseID: scope.EnterpriseId, BookID: scope.BookId, From: q.From, To: q.To, SubjectID: q.SubjectID, DepartmentID: q.DepartmentID, ProjectID: q.ProjectID}
	return &ReportResponse{Scope: scope, Entries: reports.Filter(entries, reportScope), SubjectBalances: reports.SubjectBalances(entries, reportScope), IncomeExpense: reports.IncomeExpenseSummary(entries, reportScope), DepartmentTotals: reports.DepartmentTotals(entries, reportScope), ProjectTotals: reports.ProjectTotals(entries, reportScope)}, nil
}

func (a *ReportsApi) ReportQueryHandler(c *core.WebContext) (any, *errs.Error) {
	return a.load(c)
}

func (a *ReportsApi) ReportExportCSVHandler(c *core.WebContext) ([]byte, string, *errs.Error) {
	response, err := a.load(c)
	if err != nil {
		return nil, "", err
	}
	var output bytes.Buffer
	scope := reports.Scope{EnterpriseID: response.Scope.EnterpriseId, BookID: response.Scope.BookId}
	if exportErr := reports.ExportCSV(&output, response.Entries, scope); exportErr != nil {
		return nil, "", errs.ErrOperationFailed
	}
	log := models.NewAuditLog(response.Scope.EnterpriseId, response.Scope.BookId, c.GetCurrentUid(), c.ClientIP(), c.GetHeader("User-Agent"), models.AuditResourceExport, "csv", "", "reports", models.AuditResultSuccess, "")
	if db := datastore.Container.UserStore; db == nil || db.InsertAuditLog(c, log) != nil {
		return nil, "", errs.ErrOperationFailed
	}
	return output.Bytes(), "enterprise-report.csv", nil
}
