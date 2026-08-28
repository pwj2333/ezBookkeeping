package models

import (
	"errors"
	"testing"
)

func TestValidateBalanced(t *testing.T) {
	if err := ValidateBalanced([]*VoucherLine{{DebitAmount: 100}, {CreditAmount: 100}}); err != nil {
		t.Fatalf("balanced lines rejected: %v", err)
	}
	if !errors.Is(ValidateBalanced([]*VoucherLine{{DebitAmount: 100}, {CreditAmount: 99}}), ErrVoucherNotBalanced) {
		t.Fatal("unbalanced lines accepted")
	}
	if !errors.Is(ValidateBalanced([]*VoucherLine{{DebitAmount: 1, CreditAmount: 1}}), ErrVoucherNotBalanced) {
		t.Fatal("two-sided line accepted")
	}
}

func TestNewVoucherFromApprovedExpenseAndPostLocks(t *testing.T) {
	doc := &ExpenseDocument{EnterpriseId: 1, BookId: 2, ExpenseDocumentId: 3, Status: EXPENSE_DOCUMENT_STATUS_APPROVED, TotalAmount: 110}
	detail := &ExpenseDetail{EnterpriseId: 1, BookId: 2, ExpenseDocumentId: 3, SubjectId: 9, ItemName: "Office", Quantity: 1, UnitPrice: 100, TaxRateBps: 1000, DepartmentId: 4, CashAccountId: 5}
	if err := detail.ApplyCalculatedAmounts(); err != nil {
		t.Fatal(err)
	}
	v, lines, err := NewVoucherFromExpense(doc, []*ExpenseDetail{detail}, 9, 10, 7)
	if err != nil || v.BookId != 2 || len(lines) != 2 || lines[0].DebitAmount != 110 || lines[1].CreditAmount != 110 {
		t.Fatalf("unexpected conversion: v=%+v lines=%+v err=%v", v, lines, err)
	}
	if err := v.Post(lines, 8); err != nil {
		t.Fatal(err)
	}
	if v.CanEdit() || v.CanDelete() || v.Status != VOUCHER_STATUS_POSTED {
		t.Fatal("posted voucher remained editable")
	}
	if err := v.Post(lines, 8); !errors.Is(err, ErrVoucherInvalidTransition) {
		t.Fatal("posted voucher accepted second post")
	}
}

func TestNewVoucherRequiresApproval(t *testing.T) {
	_, _, err := NewVoucherFromExpense(&ExpenseDocument{Status: EXPENSE_DOCUMENT_STATUS_DRAFT}, nil, 1, 2, 1)
	if !errors.Is(err, ErrVoucherSourceNotApproved) {
		t.Fatalf("unexpected error: %v", err)
	}
}
