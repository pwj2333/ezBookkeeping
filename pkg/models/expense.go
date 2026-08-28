package models

import (
	"errors"
	"math"
	"strings"
	"time"
)

var (
	ErrExpenseDocumentVersionConflict      = errors.New("expense document version conflict")
	ErrExpenseDocumentNotEditable          = errors.New("expense document is not editable")
	ErrExpenseDocumentInvalidTransition    = errors.New("invalid expense document status transition")
	ErrExpenseDocumentRejectReasonRequired = errors.New("expense document rejection reason required")
	ErrExpenseDocumentSelfApproval         = errors.New("expense document creator cannot approve")
)

// ExpenseDocumentStatus describes the workflow state of an expense document.
type ExpenseDocumentStatus byte

const (
	EXPENSE_DOCUMENT_STATUS_DRAFT     ExpenseDocumentStatus = 1
	EXPENSE_DOCUMENT_STATUS_SUBMITTED ExpenseDocumentStatus = 2
	EXPENSE_DOCUMENT_STATUS_REJECTED  ExpenseDocumentStatus = 3
	EXPENSE_DOCUMENT_STATUS_APPROVED  ExpenseDocumentStatus = 4
	EXPENSE_DOCUMENT_STATUS_POSTED    ExpenseDocumentStatus = 5
	EXPENSE_DOCUMENT_STATUS_VOIDED    ExpenseDocumentStatus = 6
)

// ExpenseDocument is an enterprise expense claim. Amounts are stored in the
// book's smallest currency unit (for example, cents).
type ExpenseDocument struct {
	ExpenseDocumentId int64                 `xorm:"PK"`
	EnterpriseId      int64                 `xorm:"UNIQUE(UQE_expense_document_book_no_deleted) INDEX NOT NULL"`
	BookId            int64                 `xorm:"UNIQUE(UQE_expense_document_book_no_deleted) INDEX NOT NULL"`
	DocumentNo        string                `xorm:"UNIQUE(UQE_expense_document_book_no_deleted) VARCHAR(64) NOT NULL"`
	ApplicantUid      int64                 `xorm:"INDEX NOT NULL"`
	CreatedByUid      int64                 `xorm:"INDEX NOT NULL"`
	UpdatedByUid      int64                 `xorm:"INDEX NOT NULL"`
	SubmittedByUid    int64                 `xorm:"INDEX NOT NULL"`
	ReviewedByUid     int64                 `xorm:"INDEX NOT NULL"`
	ReviewedUnixTime  int64                 `xorm:"INDEX NOT NULL"`
	RejectionReason   string                `xorm:"VARCHAR(255) NOT NULL"`
	DepartmentId      int64                 `xorm:"INDEX NOT NULL"`
	ProjectId         int64                 `xorm:"INDEX NOT NULL"`
	ExpenseDate       int64                 `xorm:"INDEX NOT NULL"`
	TotalAmount       int64                 `xorm:"NOT NULL"`
	Status            ExpenseDocumentStatus `xorm:"INDEX NOT NULL"`
	Version           int64                 `xorm:"NOT NULL"`
	CreatedUnixTime   int64
	UpdatedUnixTime   int64
	Deleted           bool `xorm:"UNIQUE(UQE_expense_document_book_no_deleted) INDEX NOT NULL"`
	DeletedUnixTime   int64
}

func (d *ExpenseDocument) transition(status ExpenseDocumentStatus, actorUid int64) {
	d.Status = status
	d.UpdatedByUid = actorUid
	d.UpdatedUnixTime = time.Now().Unix()
	d.Version++
}

// Submit moves a draft or rejected document into the approval queue.
func (d *ExpenseDocument) Submit(actor ...int64) error {
	if d == nil || d.Deleted || (d.Status != EXPENSE_DOCUMENT_STATUS_DRAFT && d.Status != EXPENSE_DOCUMENT_STATUS_REJECTED) {
		return ErrExpenseDocumentInvalidTransition
	}
	var actorUid int64
	if len(actor) > 0 {
		actorUid = actor[0]
	}
	d.SubmittedByUid = actorUid
	d.RejectionReason = ""
	d.transition(EXPENSE_DOCUMENT_STATUS_SUBMITTED, actorUid)
	return nil
}

// Approve records the reviewer and approves a submitted document. The optional
// allowSelfApprove flag is intended for explicitly configured single-person books.
func (d *ExpenseDocument) Approve(args ...interface{}) error {
	if d == nil || d.Deleted || d.Status != EXPENSE_DOCUMENT_STATUS_SUBMITTED {
		return ErrExpenseDocumentInvalidTransition
	}
	var reviewerUid int64
	allow := false
	for _, arg := range args {
		switch v := arg.(type) {
		case int64:
			reviewerUid = v
		case int:
			reviewerUid = int64(v)
		case bool:
			allow = v
		}
	}
	if d.SubmittedByUid != 0 && d.SubmittedByUid == reviewerUid && !allow {
		return ErrExpenseDocumentSelfApproval
	}
	d.ReviewedByUid = reviewerUid
	d.ReviewedUnixTime = time.Now().Unix()
	d.transition(EXPENSE_DOCUMENT_STATUS_APPROVED, reviewerUid)
	return nil
}

// Reject returns a submitted document to the rejected state. It accepts either
// Reject(reason) or Reject(reviewerUid, reason) for callers that need reviewer attribution.
func (d *ExpenseDocument) Reject(args ...interface{}) error {
	if d == nil || d.Deleted || d.Status != EXPENSE_DOCUMENT_STATUS_SUBMITTED {
		return ErrExpenseDocumentInvalidTransition
	}
	var reviewer int64
	var reason string
	for _, arg := range args {
		switch v := arg.(type) {
		case string:
			reason = v
		case int64:
			reviewer = v
		case int:
			reviewer = int64(v)
		}
	}
	if strings.TrimSpace(reason) == "" {
		return ErrExpenseDocumentRejectReasonRequired
	}
	d.ReviewedByUid = reviewer
	d.ReviewedUnixTime = time.Now().Unix()
	d.RejectionReason = strings.TrimSpace(reason)
	d.transition(EXPENSE_DOCUMENT_STATUS_REJECTED, reviewer)
	return nil
}

// Resubmit sends a rejected document back for approval.
func (d *ExpenseDocument) Resubmit(actor ...int64) error { return d.Submit(actor...) }

// Void permanently voids a document. Posted documents may be voided for
// correction, but a voided document cannot re-enter the workflow.
func (d *ExpenseDocument) Void(actor ...int64) error {
	if d == nil || d.Deleted || d.Status == EXPENSE_DOCUMENT_STATUS_VOIDED {
		return ErrExpenseDocumentInvalidTransition
	}
	var actorUid int64
	if len(actor) > 0 {
		actorUid = actor[0]
	}
	d.transition(EXPENSE_DOCUMENT_STATUS_VOIDED, actorUid)
	return nil
}

// UpdateWithVersion applies an edit only when expectedVersion matches the
// current version. The version is incremented on success, allowing API
// callers to reject stale concurrent edits without overwriting newer data.
func (d *ExpenseDocument) UpdateWithVersion(expectedVersion, actorUid int64, mutate func(*ExpenseDocument) error) error {
	if d == nil {
		return ErrExpenseDocumentNotEditable
	}
	if expectedVersion != d.Version {
		return ErrExpenseDocumentVersionConflict
	}
	if !d.CanEdit() {
		return ErrExpenseDocumentNotEditable
	}
	if mutate == nil {
		return errors.New("expense document mutation is nil")
	}
	// Keep the operation atomic from the caller's perspective if validation
	// inside mutate fails after changing fields.
	previous := *d
	if err := mutate(d); err != nil {
		*d = previous
		return err
	}
	d.Version++
	d.UpdatedByUid = actorUid
	return nil
}

// CanEdit reports whether line items and header fields may be changed.
func (d *ExpenseDocument) CanEdit() bool {
	return d != nil && !d.Deleted && (d.Status == EXPENSE_DOCUMENT_STATUS_DRAFT || d.Status == EXPENSE_DOCUMENT_STATUS_REJECTED)
}

// CanSubmit reports whether the document may enter the approval workflow.
func (d *ExpenseDocument) CanSubmit() bool {
	return d != nil && !d.Deleted && (d.Status == EXPENSE_DOCUMENT_STATUS_DRAFT || d.Status == EXPENSE_DOCUMENT_STATUS_REJECTED)
}

// ValidateTotal recalculates all details and verifies the header total. This
// keeps client-provided totals from being trusted at the API boundary.
func (d *ExpenseDocument) ValidateTotal(details []*ExpenseDetail) error {
	if d == nil || !d.CanSubmit() || len(details) == 0 {
		return errors.New("expense document cannot be submitted")
	}
	var total int64
	for _, detail := range details {
		if detail == nil {
			return errors.New("expense detail is nil")
		}
		if d.EnterpriseId > 0 && detail.EnterpriseId != d.EnterpriseId {
			return errors.New("expense detail enterprise scope mismatch")
		}
		if d.BookId > 0 && detail.BookId != d.BookId {
			return errors.New("expense detail book scope mismatch")
		}
		if d.ExpenseDocumentId > 0 && detail.ExpenseDocumentId > 0 && detail.ExpenseDocumentId != d.ExpenseDocumentId {
			return errors.New("expense detail document mismatch")
		}
		_, _, gross, err := detail.CalculateAmounts()
		if err != nil {
			return err
		}
		if gross > 0 && total > math.MaxInt64-gross {
			return errors.New("expense total overflow")
		}
		total += gross
	}
	if total != d.TotalAmount {
		return errors.New("expense total does not match details")
	}
	return nil
}

// ExpenseDetail stores one fee item on an expense document. Quantity is an
// integer count, unit price and calculated amounts use the currency minor unit.
type ExpenseDetail struct {
	ExpenseDetailId   int64  `xorm:"PK"`
	EnterpriseId      int64  `xorm:"INDEX NOT NULL"`
	BookId            int64  `xorm:"INDEX NOT NULL"`
	ExpenseDocumentId int64  `xorm:"INDEX NOT NULL"`
	SubjectId         int64  `xorm:"INDEX NOT NULL"`
	DepartmentId      int64  `xorm:"INDEX NOT NULL"`
	ProjectId         int64  `xorm:"INDEX NOT NULL"`
	CustomerId        int64  `xorm:"INDEX NOT NULL"`
	SupplierId        int64  `xorm:"INDEX NOT NULL"`
	CashAccountId     int64  `xorm:"INDEX NOT NULL"`
	ItemName          string `xorm:"VARCHAR(128) NOT NULL"`
	Quantity          int64  `xorm:"NOT NULL"`
	Unit              string `xorm:"VARCHAR(32) NOT NULL"`
	UnitPrice         int64  `xorm:"NOT NULL"`
	NetAmount         int64  `xorm:"NOT NULL"`
	TaxRateBps        int32  `xorm:"NOT NULL"`
	TaxAmount         int64  `xorm:"NOT NULL"`
	GrossAmount       int64  `xorm:"NOT NULL"`
	InvoiceNo         string `xorm:"VARCHAR(64) NOT NULL"`
	Remark            string `xorm:"VARCHAR(255) NOT NULL"`
	CreatedUnixTime   int64
	UpdatedUnixTime   int64
}

// CalculateAmounts calculates net, tax and gross amounts using integer
// arithmetic. TaxRateBps is expressed in basis points (13% == 1300).
func (d *ExpenseDetail) CalculateAmounts() (net, tax, gross int64, err error) {
	if d == nil || d.Quantity < 0 || d.UnitPrice < 0 || d.TaxRateBps < 0 || d.TaxRateBps > 10000 {
		return 0, 0, 0, errors.New("invalid expense detail amount")
	}
	if d.Quantity != 0 && d.UnitPrice > math.MaxInt64/d.Quantity {
		return 0, 0, 0, errors.New("expense amount overflow")
	}
	net = d.Quantity * d.UnitPrice
	if net != 0 && int64(d.TaxRateBps) > math.MaxInt64/net {
		return 0, 0, 0, errors.New("expense tax overflow")
	}
	// Round half up to the nearest minor currency unit.
	taxNumerator := net * int64(d.TaxRateBps)
	tax = taxNumerator / 10000
	if taxNumerator%10000 >= 5000 {
		tax++
	}
	if net > math.MaxInt64-tax {
		return 0, 0, 0, errors.New("expense gross amount overflow")
	}
	return net, tax, net + tax, nil
}

// ApplyCalculatedAmounts validates and stores server-calculated totals.
func (d *ExpenseDetail) ApplyCalculatedAmounts() error {
	net, tax, gross, err := d.CalculateAmounts()
	if err != nil {
		return err
	}
	d.NetAmount, d.TaxAmount, d.GrossAmount = net, tax, gross
	return nil
}

// ExpenseTemplateVisibility controls who may use an expense item template.
type ExpenseTemplateVisibility byte

const (
	EXPENSE_TEMPLATE_VISIBILITY_PRIVATE    ExpenseTemplateVisibility = 1
	EXPENSE_TEMPLATE_VISIBILITY_ENTERPRISE ExpenseTemplateVisibility = 2
)

// ExpenseItemTemplate is a reusable fee item definition. Private templates
// are owned by OwnerUid; enterprise templates are shared by all members.
type ExpenseItemTemplate struct {
	ExpenseItemTemplateId int64                     `xorm:"PK"`
	EnterpriseId          int64                     `xorm:"UNIQUE(UQE_expense_template_scope_name_deleted) INDEX NOT NULL"`
	BookId                int64                     `xorm:"UNIQUE(UQE_expense_template_scope_name_deleted) INDEX NOT NULL"`
	OwnerUid              int64                     `xorm:"INDEX NOT NULL"`
	Visibility            ExpenseTemplateVisibility `xorm:"UNIQUE(UQE_expense_template_scope_name_deleted) INDEX NOT NULL"`
	Name                  string                    `xorm:"UNIQUE(UQE_expense_template_scope_name_deleted) VARCHAR(128) NOT NULL"`
	SubjectId             int64                     `xorm:"NOT NULL"`
	Unit                  string                    `xorm:"VARCHAR(32) NOT NULL"`
	UnitPrice             int64                     `xorm:"NOT NULL"`
	TaxRateBps            int32                     `xorm:"NOT NULL"`
	Deleted               bool                      `xorm:"UNIQUE(UQE_expense_template_scope_name_deleted) INDEX NOT NULL"`
	CreatedUnixTime       int64
	UpdatedUnixTime       int64
	DeletedUnixTime       int64
}

// CanUse reports whether a template is visible to a user in the selected
// enterprise/book scope. Enterprise templates are shared; private templates
// are restricted to their owner.
func (t *ExpenseItemTemplate) CanUse(uid, enterpriseID, bookID int64) bool {
	if t == nil || t.Deleted || uid <= 0 || enterpriseID <= 0 || bookID <= 0 {
		return false
	}
	if t.EnterpriseId != enterpriseID || t.BookId != bookID {
		return false
	}
	if t.Visibility == EXPENSE_TEMPLATE_VISIBILITY_PRIVATE {
		return t.OwnerUid == uid
	}
	return t.Visibility == EXPENSE_TEMPLATE_VISIBILITY_ENTERPRISE
}
