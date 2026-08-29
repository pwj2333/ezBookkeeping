package reports

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestReportsFilterPostedBookAndAggregate(t *testing.T) {
	day := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	entries := []Entry{
		{EnterpriseID: 1, BookID: 2, Posted: true, Date: day, VoucherID: 10, SubjectID: 100, DepartmentID: 7, ProjectID: 8, Category: "expense", Debit: 120},
		{EnterpriseID: 1, BookID: 2, Posted: true, Date: day, VoucherID: 10, SubjectID: 200, DepartmentID: 7, ProjectID: 8, Credit: 120},
		{EnterpriseID: 1, BookID: 2, Posted: false, Date: day, SubjectID: 100, Debit: 999},
		{EnterpriseID: 9, BookID: 2, Posted: true, Date: day, SubjectID: 100, Debit: 999},
	}
	scope := Scope{EnterpriseID: 1, BookID: 2, From: day, To: day}
	balances := SubjectBalances(entries, scope)
	if len(balances) != 2 || balances[0].Balance != 120 {
		t.Fatalf("unexpected balances: %#v", balances)
	}
	if got := DepartmentTotals(entries, scope); len(got) != 1 || got[0].Amount != 0 {
		t.Fatalf("unexpected department total: %#v", got)
	}
	if got := IncomeExpenseSummary(entries, scope); got.Expense != 120 {
		t.Fatalf("unexpected summary: %#v", got)
	}
}

func TestExportCSVUsesFilteredPostedEntries(t *testing.T) {
	var out bytes.Buffer
	day := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	err := ExportCSV(&out, []Entry{{EnterpriseID: 1, BookID: 2, Posted: true, Date: day, VoucherID: 3, SubjectID: 4, Description: "office", Debit: 10}, {EnterpriseID: 1, BookID: 2, Posted: false, Date: day, VoucherID: 4}}, Scope{EnterpriseID: 1, BookID: 2})
	if err != nil {
		t.Fatal(err)
	}
	if lines := strings.Split(strings.TrimSpace(out.String()), "\n"); len(lines) != 2 || !strings.Contains(lines[1], "office") {
		t.Fatalf("unexpected csv: %q", out.String())
	}
}

func TestBalancedSampleHonorsPeriodTenantAndExportScope(t *testing.T) {
	jan := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	feb := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)
	entries := []Entry{
		{EnterpriseID: 1, BookID: 10, Posted: true, Date: jan, VoucherID: 1, SubjectID: 6001, DepartmentID: 7, ProjectID: 9, Category: "expense", Debit: 500},
		{EnterpriseID: 1, BookID: 10, Posted: true, Date: jan, VoucherID: 1, SubjectID: 1001, DepartmentID: 0, ProjectID: 0, Credit: 500},
		{EnterpriseID: 1, BookID: 10, Posted: true, Date: feb, VoucherID: 2, SubjectID: 6001, DepartmentID: 7, ProjectID: 9, Category: "expense", Debit: 800},
		{EnterpriseID: 2, BookID: 20, Posted: true, Date: jan, VoucherID: 3, SubjectID: 6001, DepartmentID: 7, ProjectID: 9, Category: "expense", Debit: 999},
	}
	scope := Scope{EnterpriseID: 1, BookID: 10, From: jan.Add(-time.Hour), To: jan.Add(time.Hour), DepartmentID: 7}
	filtered := Filter(entries, scope)
	if len(filtered) != 1 || filtered[0].Debit != 500 {
		t.Fatalf("unexpected filtered rows: %#v", filtered)
	}
	balances := SubjectBalances(entries, scope)
	if len(balances) != 1 || balances[0].Balance != 500 {
		t.Fatalf("unexpected scoped balances: %#v", balances)
	}
	if got := IncomeExpenseSummary(entries, scope); got.Expense != 500 || got.Income != 0 {
		t.Fatalf("unexpected scoped summary: %#v", got)
	}
	var out bytes.Buffer
	if err := ExportCSV(&out, entries, scope); err != nil {
		t.Fatal(err)
	}
	if lines := strings.Split(strings.TrimSpace(out.String()), "\n"); len(lines) != 2 || !strings.Contains(lines[1], ",500,0") {
		t.Fatalf("unexpected scoped export: %q", out.String())
	}
}
