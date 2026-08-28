package models

import (
	"errors"
	"testing"
)

func TestExpenseDocumentOptimisticUpdate(t *testing.T) {
	document := &ExpenseDocument{Status: EXPENSE_DOCUMENT_STATUS_DRAFT, Version: 1, TotalAmount: 100}
	if err := document.UpdateWithVersion(1, 42, func(d *ExpenseDocument) error {
		d.TotalAmount = 200
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if document.Version != 2 || document.TotalAmount != 200 || document.UpdatedByUid != 42 {
		t.Fatalf("unexpected update: version=%d total=%d updater=%d", document.Version, document.TotalAmount, document.UpdatedByUid)
	}
}

func TestExpenseDocumentRejectsStaleVersionWithoutOverwrite(t *testing.T) {
	document := &ExpenseDocument{Status: EXPENSE_DOCUMENT_STATUS_DRAFT, Version: 2, TotalAmount: 100, UpdatedByUid: 7}
	err := document.UpdateWithVersion(1, 42, func(d *ExpenseDocument) error {
		d.TotalAmount = 999
		return nil
	})
	if !errors.Is(err, ErrExpenseDocumentVersionConflict) {
		t.Fatalf("expected version conflict, got %v", err)
	}
	if document.TotalAmount != 100 || document.Version != 2 || document.UpdatedByUid != 7 {
		t.Fatal("stale update overwrote document")
	}
}

func TestExpenseDocumentStatusChangeImmediatelyStopsEditing(t *testing.T) {
	document := &ExpenseDocument{Status: EXPENSE_DOCUMENT_STATUS_DRAFT, Version: 1}
	if err := document.UpdateWithVersion(1, 10, func(d *ExpenseDocument) error {
		d.Status = EXPENSE_DOCUMENT_STATUS_SUBMITTED
		d.SubmittedByUid = 10
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if document.CanEdit() {
		t.Fatal("submitted document must not be editable")
	}
	if err := document.UpdateWithVersion(2, 11, func(d *ExpenseDocument) error {
		d.TotalAmount = 1
		return nil
	}); !errors.Is(err, ErrExpenseDocumentNotEditable) {
		t.Fatalf("expected not editable error, got %v", err)
	}
}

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

func TestExpenseDocumentRejectsCrossScopeDetails(t *testing.T) {
	document := &ExpenseDocument{EnterpriseId: 10, BookId: 20, Status: EXPENSE_DOCUMENT_STATUS_DRAFT, TotalAmount: 1}
	detail := &ExpenseDetail{EnterpriseId: 11, BookId: 20, Quantity: 1, UnitPrice: 1}
	if err := document.ValidateTotal([]*ExpenseDetail{detail}); err == nil {
		t.Fatal("cross-enterprise detail should be rejected")
	}
	detail.EnterpriseId, detail.BookId = 10, 21
	if err := document.ValidateTotal([]*ExpenseDetail{detail}); err == nil {
		t.Fatal("cross-book detail should be rejected")
	}
}

func TestExpenseItemTemplateVisibility(t *testing.T) {
	template := &ExpenseItemTemplate{EnterpriseId: 1, BookId: 2, OwnerUid: 7, Visibility: EXPENSE_TEMPLATE_VISIBILITY_PRIVATE}
	if !template.CanUse(7, 1, 2) || template.CanUse(8, 1, 2) || template.CanUse(7, 9, 2) {
		t.Fatal("private template visibility check failed")
	}
	template.Visibility = EXPENSE_TEMPLATE_VISIBILITY_ENTERPRISE
	if !template.CanUse(8, 1, 2) {
		t.Fatal("enterprise template should be shared")
	}
	template.Deleted = true
	if template.CanUse(8, 1, 2) {
		t.Fatal("deleted template must not be usable")
	}
}

func TestExpenseDocumentApprovalWorkflow(t *testing.T) {
	d := &ExpenseDocument{Status: EXPENSE_DOCUMENT_STATUS_DRAFT, Version: 1, CreatedByUid: 10}
	if err := d.Submit(10); err != nil || d.Status != EXPENSE_DOCUMENT_STATUS_SUBMITTED || d.SubmittedByUid != 10 {
		t.Fatalf("submit failed: %v", err)
	}
	if err := d.Approve(10); !errors.Is(err, ErrExpenseDocumentSelfApproval) {
		t.Fatalf("expected self approval rejection, got %v", err)
	}
	if err := d.Reject(20, "missing invoice"); err != nil || d.Status != EXPENSE_DOCUMENT_STATUS_REJECTED || d.ReviewedByUid != 20 || d.RejectionReason != "missing invoice" {
		t.Fatalf("reject failed: %v", err)
	}
	if err := d.Resubmit(10); err != nil || d.Status != EXPENSE_DOCUMENT_STATUS_SUBMITTED {
		t.Fatalf("resubmit failed: %v", err)
	}
	if err := d.Approve(20); err != nil || d.Status != EXPENSE_DOCUMENT_STATUS_APPROVED || d.ReviewedByUid != 20 || d.ReviewedUnixTime == 0 {
		t.Fatalf("approve failed: %v", err)
	}
	if err := d.Resubmit(10); !errors.Is(err, ErrExpenseDocumentInvalidTransition) {
		t.Fatalf("approved document should not resubmit, got %v", err)
	}
}

func TestExpenseDocumentRejectRequiresReasonAndVoidIsTerminal(t *testing.T) {
	d := &ExpenseDocument{Status: EXPENSE_DOCUMENT_STATUS_SUBMITTED}
	if err := d.Reject(" "); !errors.Is(err, ErrExpenseDocumentRejectReasonRequired) {
		t.Fatalf("expected required reason, got %v", err)
	}
	if err := d.Void(9); err != nil || d.Status != EXPENSE_DOCUMENT_STATUS_VOIDED {
		t.Fatalf("void failed: %v", err)
	}
	if err := d.Resubmit(9); !errors.Is(err, ErrExpenseDocumentInvalidTransition) {
		t.Fatalf("voided document should be terminal, got %v", err)
	}
}
