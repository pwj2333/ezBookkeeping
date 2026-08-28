package models

import "testing"

func TestExpenseDetailCalculatesIntegerAmounts(t *testing.T) {
	detail := &ExpenseDetail{Quantity: 3, UnitPrice: 1250, TaxRateBps: 1300}
	net, tax, gross, err := detail.CalculateAmounts()
	if err != nil {
		t.Fatal(err)
	}
	if net != 3750 || tax != 488 || gross != 4238 {
		t.Fatalf("unexpected amounts: net=%d tax=%d gross=%d", net, tax, gross)
	}
	if err := detail.ApplyCalculatedAmounts(); err != nil || detail.GrossAmount != 4238 {
		t.Fatalf("failed to apply calculated amounts: %v", err)
	}
}

func TestExpenseDetailRejectsInvalidAndOverflowAmounts(t *testing.T) {
	if _, _, _, err := (&ExpenseDetail{Quantity: -1}).CalculateAmounts(); err == nil {
		t.Fatal("negative quantity should be rejected")
	}
	if _, _, _, err := (&ExpenseDetail{Quantity: 2, UnitPrice: 1, TaxRateBps: 10001}).CalculateAmounts(); err == nil {
		t.Fatal("invalid tax rate should be rejected")
	}
	if _, _, _, err := (&ExpenseDetail{Quantity: 2, UnitPrice: 1 << 62}).CalculateAmounts(); err == nil {
		t.Fatal("amount overflow should be rejected")
	}
}

func TestExpenseDocumentEditRestrictions(t *testing.T) {
	document := &ExpenseDocument{Status: EXPENSE_DOCUMENT_STATUS_DRAFT}
	if !document.CanEdit() || !document.CanSubmit() {
		t.Fatal("draft document should be editable and submittable")
	}
	document.Status = EXPENSE_DOCUMENT_STATUS_APPROVED
	if document.CanEdit() || document.CanSubmit() {
		t.Fatal("approved document must not be edited or resubmitted")
	}
}

func TestExpenseDocumentValidatesDetailTotal(t *testing.T) {
	document := &ExpenseDocument{Status: EXPENSE_DOCUMENT_STATUS_DRAFT, TotalAmount: 4238}
	details := []*ExpenseDetail{{Quantity: 3, UnitPrice: 1250, TaxRateBps: 1300}}
	if err := document.ValidateTotal(details); err != nil {
		t.Fatal(err)
	}
	document.TotalAmount = 4237
	if err := document.ValidateTotal(details); err == nil {
		t.Fatal("mismatched detail total should be rejected")
	}
}
