// Package reports contains the read-only, book-scoped reporting primitives.
package reports

import (
	"encoding/csv"
	"fmt"
	"io"
	"sort"
	"time"
)

// Entry is a posted voucher line projected for reporting. Amounts are minor
// currency units; Category is an optional server-resolved subject class.
type Entry struct {
	EnterpriseID int64     `json:"enterprise_id"`
	BookID       int64     `json:"book_id"`
	Posted       bool      `json:"posted"`
	Date         time.Time `json:"date"`
	VoucherID    int64     `json:"voucher_id"`
	SubjectID    int64     `json:"subject_id"`
	DepartmentID int64     `json:"department_id"`
	ProjectID    int64     `json:"project_id"`
	Description  string    `json:"description"`
	Category     string    `json:"category"`
	Debit        int64     `json:"debit"`
	Credit       int64     `json:"credit"`
}

type Scope struct {
	EnterpriseID int64
	BookID       int64
	From         time.Time
	To           time.Time
	SubjectID    int64
	DepartmentID int64
	ProjectID    int64
}

func (s Scope) matches(e Entry) bool {
	if s.EnterpriseID <= 0 || s.BookID <= 0 || !e.Posted || e.EnterpriseID != s.EnterpriseID || e.BookID != s.BookID {
		return false
	}
	if !s.From.IsZero() && e.Date.Before(s.From) || !s.To.IsZero() && e.Date.After(s.To) {
		return false
	}
	return (s.SubjectID == 0 || e.SubjectID == s.SubjectID) &&
		(s.DepartmentID == 0 || e.DepartmentID == s.DepartmentID) &&
		(s.ProjectID == 0 || e.ProjectID == s.ProjectID)
}

func Filter(entries []Entry, scope Scope) []Entry {
	result := make([]Entry, 0, len(entries))
	for _, entry := range entries {
		if scope.matches(entry) {
			result = append(result, entry)
		}
	}
	return result
}

type SubjectBalance struct {
	SubjectID int64 `json:"subject_id"`
	Debit     int64 `json:"debit"`
	Credit    int64 `json:"credit"`
	Balance   int64 `json:"balance"`
}
type DimensionTotal struct {
	DimensionID int64 `json:"dimension_id"`
	Amount      int64 `json:"amount"`
}
type IncomeExpense struct {
	Income  int64 `json:"income"`
	Expense int64 `json:"expense"`
}

func SubjectBalances(entries []Entry, scope Scope) []SubjectBalance {
	bySubject := make(map[int64]*SubjectBalance)
	for _, e := range Filter(entries, scope) {
		row := bySubject[e.SubjectID]
		if row == nil {
			row = &SubjectBalance{SubjectID: e.SubjectID}
			bySubject[e.SubjectID] = row
		}
		row.Debit += e.Debit
		row.Credit += e.Credit
		row.Balance += e.Debit - e.Credit
	}
	result := make([]SubjectBalance, 0, len(bySubject))
	for _, row := range bySubject {
		result = append(result, *row)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].SubjectID < result[j].SubjectID })
	return result
}

func IncomeExpenseSummary(entries []Entry, scope Scope) IncomeExpense {
	var result IncomeExpense
	for _, e := range Filter(entries, scope) {
		switch e.Category {
		case "income":
			result.Income += e.Credit - e.Debit
		case "expense":
			result.Expense += e.Debit - e.Credit
		}
	}
	return result
}

func DepartmentTotals(entries []Entry, scope Scope) []DimensionTotal {
	return dimensionTotals(entries, scope, true)
}
func ProjectTotals(entries []Entry, scope Scope) []DimensionTotal {
	return dimensionTotals(entries, scope, false)
}

func dimensionTotals(entries []Entry, scope Scope, department bool) []DimensionTotal {
	byDimension := make(map[int64]int64)
	for _, e := range Filter(entries, scope) {
		id := e.ProjectID
		if department {
			id = e.DepartmentID
		}
		byDimension[id] += e.Debit - e.Credit
	}
	result := make([]DimensionTotal, 0, len(byDimension))
	for id, amount := range byDimension {
		result = append(result, DimensionTotal{DimensionID: id, Amount: amount})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].DimensionID < result[j].DimensionID })
	return result
}

func ExportCSV(w io.Writer, entries []Entry, scope Scope) error {
	cw := csv.NewWriter(w)
	if err := cw.Write([]string{"enterprise_id", "book_id", "date", "voucher_id", "subject_id", "department_id", "project_id", "description", "debit", "credit"}); err != nil {
		return err
	}
	for _, e := range Filter(entries, scope) {
		if err := cw.Write([]string{fmt.Sprint(e.EnterpriseID), fmt.Sprint(e.BookID), e.Date.Format(time.RFC3339), fmt.Sprint(e.VoucherID), fmt.Sprint(e.SubjectID), fmt.Sprint(e.DepartmentID), fmt.Sprint(e.ProjectID), e.Description, fmt.Sprint(e.Debit), fmt.Sprint(e.Credit)}); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}
