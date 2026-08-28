package models

import (
	"errors"
	"time"
)

var (
	ErrVoucherInvalidTransition = errors.New("invalid voucher status transition")
	ErrVoucherNotEditable       = errors.New("voucher is not editable")
	ErrVoucherNotBalanced       = errors.New("voucher journal is not balanced")
	ErrVoucherSourceNotApproved = errors.New("expense document is not approved")
)

// VoucherStatus describes the lifecycle of a journal voucher.
type VoucherStatus byte

const (
	VOUCHER_STATUS_DRAFT    VoucherStatus = 1
	VOUCHER_STATUS_POSTED   VoucherStatus = 2
	VOUCHER_STATUS_VOIDED   VoucherStatus = 3
	VOUCHER_STATUS_REVERSED VoucherStatus = 4
)

// Voucher is the book-scoped accounting document generated from an approved
// business document.
type Voucher struct {
	VoucherId               int64         `xorm:"PK"`
	EnterpriseId            int64         `xorm:"INDEX NOT NULL"`
	BookId                  int64         `xorm:"UNIQUE(UQE_voucher_book_no_deleted) INDEX NOT NULL"`
	VoucherNo               string        `xorm:"UNIQUE(UQE_voucher_book_no_deleted) VARCHAR(64) NOT NULL"`
	SourceExpenseDocumentId int64         `xorm:"INDEX NOT NULL"`
	CreatedByUid            int64         `xorm:"INDEX NOT NULL"`
	ReviewedByUid           int64         `xorm:"INDEX NOT NULL"`
	PostedByUid             int64         `xorm:"INDEX NOT NULL"`
	PostedUnixTime          int64         `xorm:"INDEX NOT NULL"`
	Status                  VoucherStatus `xorm:"INDEX NOT NULL"`
	Version                 int64         `xorm:"NOT NULL"`
	Deleted                 bool          `xorm:"UNIQUE(UQE_voucher_book_no_deleted) INDEX NOT NULL"`
	CreatedUnixTime         int64
	UpdatedUnixTime         int64
	DeletedUnixTime         int64
}

// CanEdit and CanDelete intentionally share the same rule: posted vouchers
// can only be voided or reversed, preserving the audit trail.
func (v *Voucher) CanEdit() bool {
	return v != nil && !v.Deleted && v.Status == VOUCHER_STATUS_DRAFT
}

func (v *Voucher) CanDelete() bool { return v.CanEdit() }

// Post validates journal lines and permanently locks the voucher for edits.
func (v *Voucher) Post(lines []*VoucherLine, actorUid int64) error {
	if v == nil || v.Deleted || v.Status != VOUCHER_STATUS_DRAFT {
		return ErrVoucherInvalidTransition
	}
	if err := ValidateBalanced(lines); err != nil {
		return err
	}
	v.Status = VOUCHER_STATUS_POSTED
	v.PostedByUid = actorUid
	v.PostedUnixTime = time.Now().Unix()
	v.UpdatedUnixTime = v.PostedUnixTime
	v.Version++
	return nil
}

func (v *Voucher) Void(actorUid int64) error {
	if v == nil || v.Deleted || v.Status != VOUCHER_STATUS_POSTED {
		return ErrVoucherInvalidTransition
	}
	v.Status = VOUCHER_STATUS_VOIDED
	v.UpdatedUnixTime = time.Now().Unix()
	v.Version++
	_ = actorUid // retained for service/audit attribution
	return nil
}

func (v *Voucher) Reverse(actorUid int64) error {
	if v == nil || v.Deleted || v.Status != VOUCHER_STATUS_POSTED {
		return ErrVoucherInvalidTransition
	}
	v.Status = VOUCHER_STATUS_REVERSED
	v.UpdatedUnixTime = time.Now().Unix()
	v.Version++
	_ = actorUid
	return nil
}

// VoucherLine is one debit or credit line in a voucher. Auxiliary IDs are
// optional book-level dimensions (department, project, customer, supplier,
// and cash account).
type VoucherLine struct {
	VoucherLineId   int64  `xorm:"PK"`
	VoucherId       int64  `xorm:"INDEX NOT NULL"`
	BookId          int64  `xorm:"INDEX NOT NULL"`
	SubjectId       int64  `xorm:"INDEX NOT NULL"`
	DepartmentId    int64  `xorm:"INDEX NOT NULL"`
	ProjectId       int64  `xorm:"INDEX NOT NULL"`
	CustomerId      int64  `xorm:"INDEX NOT NULL"`
	SupplierId      int64  `xorm:"INDEX NOT NULL"`
	CashAccountId   int64  `xorm:"INDEX NOT NULL"`
	Summary         string `xorm:"VARCHAR(255) NOT NULL"`
	DebitAmount     int64  `xorm:"NOT NULL"`
	CreditAmount    int64  `xorm:"NOT NULL"`
	LineOrder       int    `xorm:"NOT NULL"`
	CreatedUnixTime int64
}

// ValidateBalanced requires at least one line, non-negative one-sided amounts,
// and equal debit/credit totals.
func ValidateBalanced(lines []*VoucherLine) error {
	if len(lines) == 0 {
		return ErrVoucherNotBalanced
	}
	var debit, credit int64
	for _, line := range lines {
		if line == nil || line.DebitAmount < 0 || line.CreditAmount < 0 || (line.DebitAmount > 0 && line.CreditAmount > 0) {
			return ErrVoucherNotBalanced
		}
		debit += line.DebitAmount
		credit += line.CreditAmount
	}
	if debit == 0 || debit != credit {
		return ErrVoucherNotBalanced
	}
	return nil
}

// NewVoucherFromExpense converts an approved expense document into a voucher:
// each fee detail debits its expense subject and the aggregate credits the cash
// subject. The caller supplies the corresponding cash/expense chart subjects.
func NewVoucherFromExpense(doc *ExpenseDocument, details []*ExpenseDetail, expenseSubjectId, cashSubjectId, creatorUid int64) (*Voucher, []*VoucherLine, error) {
	if doc == nil || doc.Status != EXPENSE_DOCUMENT_STATUS_APPROVED || doc.Deleted {
		return nil, nil, ErrVoucherSourceNotApproved
	}
	if len(details) == 0 {
		return nil, nil, ErrVoucherNotBalanced
	}
	var total int64
	for _, detail := range details {
		if detail == nil || detail.EnterpriseId != doc.EnterpriseId || detail.BookId != doc.BookId || (doc.ExpenseDocumentId > 0 && detail.ExpenseDocumentId != doc.ExpenseDocumentId) {
			return nil, nil, errors.New("expense detail scope mismatch")
		}
		if err := detail.ApplyCalculatedAmounts(); err != nil {
			return nil, nil, err
		}
		total += detail.GrossAmount
	}
	if total != doc.TotalAmount {
		return nil, nil, errors.New("expense total does not match details")
	}
	if expenseSubjectId <= 0 || cashSubjectId <= 0 {
		return nil, nil, errors.New("voucher subject is required")
	}
	v := &Voucher{EnterpriseId: doc.EnterpriseId, BookId: doc.BookId, SourceExpenseDocumentId: doc.ExpenseDocumentId, CreatedByUid: creatorUid, Status: VOUCHER_STATUS_DRAFT, Version: 1}
	lines := make([]*VoucherLine, 0, len(details)+1)
	for i, detail := range details {
		lines = append(lines, &VoucherLine{BookId: doc.BookId, SubjectId: expenseSubjectId, DepartmentId: detail.DepartmentId, ProjectId: detail.ProjectId, CustomerId: detail.CustomerId, SupplierId: detail.SupplierId, CashAccountId: detail.CashAccountId, Summary: detail.ItemName, DebitAmount: detail.GrossAmount, LineOrder: i + 1})
	}
	lines = append(lines, &VoucherLine{BookId: doc.BookId, SubjectId: cashSubjectId, Summary: "expense payment", CreditAmount: doc.TotalAmount, LineOrder: len(lines) + 1})
	return v, lines, ValidateBalanced(lines)
}
