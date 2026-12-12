package api

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/mayswind/ezbookkeeping/pkg/core"
	"github.com/mayswind/ezbookkeeping/pkg/datastore"
	"github.com/mayswind/ezbookkeeping/pkg/errs"
	"github.com/mayswind/ezbookkeeping/pkg/models"
	"github.com/mayswind/ezbookkeeping/pkg/settings"
)

type ExpensesApi struct{ ApiUsingConfig }

var Expenses = &ExpensesApi{ApiUsingConfig: ApiUsingConfig{container: settings.Container}}

type ExpenseCreateRequest struct {
	EnterpriseID int64                  `json:"enterprise_id"`
	BookID       int64                  `json:"book_id"`
	ExpenseDate  int64                  `json:"expense_date"`
	Details      []ExpenseDetailRequest `json:"details"`
}

type ExpenseDetailRequest struct {
	SubjectID  int64  `json:"subject_id"`
	ItemName   string `json:"item_name"`
	Quantity   int64  `json:"quantity"`
	Unit       string `json:"unit"`
	UnitPrice  int64  `json:"unit_price"`
	TaxRateBps int32  `json:"tax_rate_bps"`
}

type ExpenseTransitionRequest struct {
	EnterpriseID int64 `json:"enterprise_id"`
	BookID       int64 `json:"book_id"`
	ID           int64 `json:"id"`
	Version      int64 `json:"version"`
}

type ExpenseRejectRequest struct {
	ExpenseTransitionRequest
	RejectionReason string `json:"rejection_reason"`
}

type ExpenseUpdateRequest struct {
	ExpenseCreateRequest
	ID      int64 `json:"id"`
	Version int64 `json:"version"`
}

type ExpenseGetRequest struct {
	EnterpriseID int64 `form:"enterprise_id"`
	BookID       int64 `form:"book_id"`
	ID           int64 `form:"id"`
}

type ExpenseListRequest struct {
	EnterpriseID int64                        `form:"enterprise_id"`
	BookID       int64                        `form:"book_id"`
	Status       models.ExpenseDocumentStatus `form:"status"`
}

type ExpenseDocumentInfo struct {
	ID              int64                        `json:"id"`
	EnterpriseID    int64                        `json:"enterprise_id"`
	BookID          int64                        `json:"book_id"`
	ExpenseDate     int64                        `json:"expense_date"`
	TotalAmount     int64                        `json:"total_amount"`
	Status          models.ExpenseDocumentStatus `json:"status"`
	Version         int64                        `json:"version"`
	RejectionReason string                       `json:"rejection_reason,omitempty"`
	Details         []ExpenseDetailInfo          `json:"details"`
}

type ExpenseListResponse struct {
	Items []*ExpenseDocumentInfo `json:"items"`
	Total int64                  `json:"total"`
}

type ExpenseDetailInfo struct {
	ID          int64  `json:"id"`
	SubjectID   int64  `json:"subject_id"`
	ItemName    string `json:"item_name"`
	Quantity    int64  `json:"quantity"`
	Unit        string `json:"unit"`
	UnitPrice   int64  `json:"unit_price"`
	TaxRateBps  int32  `json:"tax_rate_bps"`
	NetAmount   int64  `json:"net_amount"`
	TaxAmount   int64  `json:"tax_amount"`
	GrossAmount int64  `json:"gross_amount"`
}

func (a *ExpensesApi) CreateHandler(c *core.WebContext) (any, *errs.Error) {
	var req ExpenseCreateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		return nil, errs.NewIncompleteOrIncorrectSubmissionError(err)
	}
	if req.ExpenseDate <= 0 || len(req.Details) == 0 {
		return nil, errs.ErrIncompleteOrIncorrectSubmission
	}

	store, scopeErr := expenseStoreAndPermission(c, req.EnterpriseID, req.BookID, "expense:create")
	if scopeErr != nil {
		return nil, scopeErr
	}
	uid := c.GetCurrentUid()
	document := &models.ExpenseDocument{
		EnterpriseId: req.EnterpriseID, BookId: req.BookID, DocumentNo: fmt.Sprintf("EXP-%d-%d", time.Now().UnixNano(), uid),
		ApplicantUid: uid, CreatedByUid: uid, UpdatedByUid: uid, ExpenseDate: req.ExpenseDate,
		Status: models.EXPENSE_DOCUMENT_STATUS_DRAFT, Version: 1,
	}
	details := make([]*models.ExpenseDetail, len(req.Details))
	for i, input := range req.Details {
		if input.SubjectID <= 0 || strings.TrimSpace(input.ItemName) == "" {
			return nil, errs.ErrIncompleteOrIncorrectSubmission
		}
		var subject models.AccountingSubject
		found, err := store.Choose(req.EnterpriseID).NewSession(c).Where("subject_id = ? AND book_id = ? AND deleted = ?", input.SubjectID, req.BookID, false).Get(&subject)
		if err != nil {
			return nil, errs.ErrOperationFailed
		}
		if !found || !subject.CanPost() {
			return nil, errs.ErrIncompleteOrIncorrectSubmission
		}
		detail := &models.ExpenseDetail{EnterpriseId: req.EnterpriseID, BookId: req.BookID, SubjectId: input.SubjectID, ItemName: strings.TrimSpace(input.ItemName), Quantity: input.Quantity, Unit: input.Unit, UnitPrice: input.UnitPrice, TaxRateBps: input.TaxRateBps}
		if err := detail.ApplyCalculatedAmounts(); err != nil {
			return nil, errs.ErrIncompleteOrIncorrectSubmission
		}
		if detail.GrossAmount > 0 && document.TotalAmount > math.MaxInt64-detail.GrossAmount {
			return nil, errs.ErrIncompleteOrIncorrectSubmission
		}
		document.TotalAmount += detail.GrossAmount
		details[i] = detail
	}
	if err := document.ValidateTotal(details); err != nil {
		return nil, errs.ErrIncompleteOrIncorrectSubmission
	}

	if err := store.DoTransaction(req.EnterpriseID, c, func(sess datastore.DatabaseSession) error {
		if _, err := sess.Insert(document); err != nil {
			return err
		}
		for _, detail := range details {
			detail.ExpenseDocumentId = document.ExpenseDocumentId
		}
		if _, err := sess.Insert(details); err != nil {
			return err
		}
		_, err := sess.Insert(models.NewAuditLog(req.EnterpriseID, req.BookID, uid, c.ClientIP(), c.GetHeader("User-Agent"), models.AuditResourceExpense, "create", "", "draft", models.AuditResultSuccess, ""))
		return err
	}); err != nil {
		return nil, errs.ErrOperationFailed
	}
	return expenseDocumentInfo(document, details), nil
}

func (a *ExpensesApi) UpdateHandler(c *core.WebContext) (any, *errs.Error) {
	var req ExpenseUpdateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		return nil, errs.NewIncompleteOrIncorrectSubmissionError(err)
	}
	if req.ID <= 0 || req.Version <= 0 || req.ExpenseDate <= 0 || len(req.Details) == 0 {
		return nil, errs.ErrIncompleteOrIncorrectSubmission
	}
	store, scopeErr := expenseStoreAndPermission(c, req.EnterpriseID, req.BookID, "expense:update")
	if scopeErr != nil {
		return nil, scopeErr
	}
	details, err := expenseDetailsFromRequest(c, store, req.ExpenseCreateRequest)
	if err != nil {
		return nil, errs.ErrIncompleteOrIncorrectSubmission
	}
	uid := c.GetCurrentUid()
	var document models.ExpenseDocument
	if err := store.DoTransaction(req.EnterpriseID, c, func(sess datastore.DatabaseSession) error {
		found, err := sess.Where("expense_document_id = ? AND enterprise_id = ? AND book_id = ? AND deleted = ?", req.ID, req.EnterpriseID, req.BookID, false).Get(&document)
		if err != nil || !found {
			return errExpenseTransitionInvalid
		}
		if err := document.UpdateWithVersion(req.Version, uid, func(d *models.ExpenseDocument) error {
			d.ExpenseDate = req.ExpenseDate
			var total int64
			for _, detail := range details {
				if detail.GrossAmount > 0 && total > math.MaxInt64-detail.GrossAmount {
					return errExpenseAmountInvalid
				}
				total += detail.GrossAmount
			}
			d.TotalAmount = total
			if err := d.ValidateTotal(details); err != nil {
				return err
			}
			d.UpdatedUnixTime = time.Now().Unix()
			return nil
		}); err != nil {
			return errExpenseTransitionInvalid
		}
		for _, detail := range details {
			detail.ExpenseDocumentId = document.ExpenseDocumentId
		}
		if _, err := sess.Where("expense_document_id = ? AND enterprise_id = ? AND book_id = ?", document.ExpenseDocumentId, req.EnterpriseID, req.BookID).Delete(new(models.ExpenseDetail)); err != nil {
			return err
		}
		if _, err := sess.Insert(details); err != nil {
			return err
		}
		if _, err := sess.ID(document.ExpenseDocumentId).Cols("expense_date", "total_amount", "updated_by_uid", "updated_unix_time", "version").Update(&document); err != nil {
			return err
		}
		_, err = sess.Insert(models.NewAuditLog(req.EnterpriseID, req.BookID, uid, c.ClientIP(), c.GetHeader("User-Agent"), models.AuditResourceExpense, "update", "", "draft", models.AuditResultSuccess, ""))
		return err
	}); err != nil {
		if err == errExpenseTransitionInvalid {
			return nil, errs.ErrIncompleteOrIncorrectSubmission
		}
		return nil, errs.ErrOperationFailed
	}
	return expenseDocumentInfo(&document, details), nil
}

func (a *ExpensesApi) GetHandler(c *core.WebContext) (any, *errs.Error) {
	var req ExpenseGetRequest
	if err := c.ShouldBindQuery(&req); err != nil {
		return nil, errs.NewIncompleteOrIncorrectSubmissionError(err)
	}
	if req.ID <= 0 {
		return nil, errs.ErrIncompleteOrIncorrectSubmission
	}
	store, scopeErr := expenseStoreAndPermission(c, req.EnterpriseID, req.BookID, "expense:read")
	if scopeErr != nil {
		return nil, scopeErr
	}
	var document models.ExpenseDocument
	found, err := store.Choose(req.EnterpriseID).NewSession(c).Where("expense_document_id = ? AND enterprise_id = ? AND book_id = ? AND deleted = ?", req.ID, req.EnterpriseID, req.BookID, false).Get(&document)
	if err != nil {
		return nil, errs.ErrOperationFailed
	}
	if !found {
		return nil, errs.ErrIncompleteOrIncorrectSubmission
	}
	details, err := loadExpenseDetails(store.Choose(req.EnterpriseID).NewSession(c), document.ExpenseDocumentId, req.EnterpriseID, req.BookID)
	if err != nil {
		return nil, errs.ErrOperationFailed
	}
	return expenseDocumentInfo(&document, details), nil
}

func (a *ExpensesApi) ListHandler(c *core.WebContext) (any, *errs.Error) {
	var req ExpenseListRequest
	if err := c.ShouldBindQuery(&req); err != nil {
		return nil, errs.NewIncompleteOrIncorrectSubmissionError(err)
	}
	store, scopeErr := expenseStoreAndPermission(c, req.EnterpriseID, req.BookID, "expense:read")
	if scopeErr != nil {
		return nil, scopeErr
	}
	sess := store.Choose(req.EnterpriseID).NewSession(c)
	query := sess.Where("enterprise_id = ? AND book_id = ? AND deleted = ?", req.EnterpriseID, req.BookID, false)
	if req.Status > 0 {
		query = query.And("status = ?", req.Status)
	}
	total, err := query.Count(new(models.ExpenseDocument))
	if err != nil {
		return nil, errs.ErrOperationFailed
	}
	documents := make([]*models.ExpenseDocument, 0)
	if err := query.OrderBy("expense_document_id DESC").Find(&documents); err != nil {
		return nil, errs.ErrOperationFailed
	}
	items := make([]*ExpenseDocumentInfo, len(documents))
	for i, document := range documents {
		details, err := loadExpenseDetails(store.Choose(req.EnterpriseID).NewSession(c), document.ExpenseDocumentId, req.EnterpriseID, req.BookID)
		if err != nil {
			return nil, errs.ErrOperationFailed
		}
		items[i] = expenseDocumentInfo(document, details)
	}
	return &ExpenseListResponse{Items: items, Total: total}, nil
}

func (a *ExpensesApi) SubmitHandler(c *core.WebContext) (any, *errs.Error) {
	return a.transition(c, "expense:create", "submit", func(document *models.ExpenseDocument, uid int64) error { return document.Submit(uid) }, []string{"status", "submitted_by_uid", "rejection_reason", "updated_by_uid", "updated_unix_time", "version"})
}

func (a *ExpensesApi) ApproveHandler(c *core.WebContext) (any, *errs.Error) {
	return a.transition(c, "expense:approve", "approve", func(document *models.ExpenseDocument, uid int64) error { return document.Approve(uid) }, []string{"status", "reviewed_by_uid", "reviewed_unix_time", "updated_by_uid", "updated_unix_time", "version"})
}

func (a *ExpensesApi) RejectHandler(c *core.WebContext) (any, *errs.Error) {
	var req ExpenseRejectRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		return nil, errs.NewIncompleteOrIncorrectSubmissionError(err)
	}
	if strings.TrimSpace(req.RejectionReason) == "" {
		return nil, errs.ErrIncompleteOrIncorrectSubmission
	}
	return a.transitionWithRequest(c, req.ExpenseTransitionRequest, "expense:approve", "reject", func(document *models.ExpenseDocument, uid int64) error {
		return document.Reject(uid, req.RejectionReason)
	}, []string{"status", "reviewed_by_uid", "reviewed_unix_time", "rejection_reason", "updated_by_uid", "updated_unix_time", "version"})
}

func (a *ExpensesApi) VoidHandler(c *core.WebContext) (any, *errs.Error) {
	return a.transition(c, "expense:void", "void", func(document *models.ExpenseDocument, uid int64) error { return document.Void(uid) }, []string{"status", "updated_by_uid", "updated_unix_time", "version"})
}

func (a *ExpensesApi) transition(c *core.WebContext, permission, action string, transition func(*models.ExpenseDocument, int64) error, columns []string) (any, *errs.Error) {
	var req ExpenseTransitionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		return nil, errs.NewIncompleteOrIncorrectSubmissionError(err)
	}
	if req.ID <= 0 || req.Version <= 0 {
		return nil, errs.ErrIncompleteOrIncorrectSubmission
	}
	return a.transitionWithRequest(c, req, permission, action, transition, columns)
}

func (a *ExpensesApi) transitionWithRequest(c *core.WebContext, req ExpenseTransitionRequest, permission, action string, transition func(*models.ExpenseDocument, int64) error, columns []string) (any, *errs.Error) {
	if req.ID <= 0 || req.Version <= 0 {
		return nil, errs.ErrIncompleteOrIncorrectSubmission
	}
	store, scopeErr := expenseStoreAndPermission(c, req.EnterpriseID, req.BookID, permission)
	if scopeErr != nil {
		return nil, scopeErr
	}

	uid := c.GetCurrentUid()
	var document models.ExpenseDocument
	var details []*models.ExpenseDetail
	if err := store.DoTransaction(req.EnterpriseID, c, func(sess datastore.DatabaseSession) error {
		found, err := sess.Where("expense_document_id = ? AND enterprise_id = ? AND book_id = ? AND deleted = ?", req.ID, req.EnterpriseID, req.BookID, false).Get(&document)
		if err != nil || !found || document.Version != req.Version {
			return errExpenseTransitionInvalid
		}
		if err := transition(&document, uid); err != nil {
			return errExpenseTransitionInvalid
		}
		if _, err := sess.ID(document.ExpenseDocumentId).Cols(columns...).Update(&document); err != nil {
			return err
		}
		if err := sess.Where("expense_document_id = ? AND enterprise_id = ? AND book_id = ?", document.ExpenseDocumentId, req.EnterpriseID, req.BookID).Find(&details); err != nil {
			return err
		}
		_, err = sess.Insert(models.NewAuditLog(req.EnterpriseID, req.BookID, uid, c.ClientIP(), c.GetHeader("User-Agent"), models.AuditResourceExpense, action, "", fmt.Sprintf("status:%d", document.Status), models.AuditResultSuccess, ""))
		return err
	}); err != nil {
		if err == errExpenseTransitionInvalid {
			return nil, errs.ErrIncompleteOrIncorrectSubmission
		}
		return nil, errs.ErrOperationFailed
	}
	return expenseDocumentInfo(&document, details), nil
}

func expenseStoreAndPermission(c *core.WebContext, enterpriseID, bookID int64, permission string) (*datastore.DataStore, *errs.Error) {
	uid := c.GetCurrentUid()
	store := datastore.Container.UserStore
	if uid <= 0 || enterpriseID <= 0 || bookID <= 0 || store == nil {
		return nil, errs.ErrUnauthorizedAccess
	}
	sess := store.Choose(enterpriseID).NewSession(c)
	scope := core.EnterpriseScope{EnterpriseId: enterpriseID, BookId: bookID}
	ok, err := datastore.ValidateEnterpriseScope(sess, uid, scope)
	if err != nil {
		return nil, errs.ErrOperationFailed
	}
	if !ok {
		return nil, errs.ErrUnauthorizedAccess
	}
	var member models.EnterpriseMember
	found, err := store.Choose(enterpriseID).NewSession(c).Where("enterprise_id = ? AND uid = ? AND deleted = ? AND status = ?", enterpriseID, uid, false, models.ENTERPRISE_MEMBER_STATUS_ACTIVE).Get(&member)
	if err != nil {
		return nil, errs.ErrOperationFailed
	}
	if !found {
		return nil, errs.ErrUnauthorizedAccess
	}
	permissions, err := enterprisePermissions(store.Choose(enterpriseID).NewSession(c), enterpriseID, member.Role)
	if err != nil {
		return nil, errs.ErrOperationFailed
	}
	for _, candidate := range permissions {
		if candidate == permission {
			return store, nil
		}
	}
	return nil, errs.ErrUnauthorizedAccess
}

func expenseDocumentInfo(document *models.ExpenseDocument, details []*models.ExpenseDetail) *ExpenseDocumentInfo {
	response := &ExpenseDocumentInfo{ID: document.ExpenseDocumentId, EnterpriseID: document.EnterpriseId, BookID: document.BookId, ExpenseDate: document.ExpenseDate, TotalAmount: document.TotalAmount, Status: document.Status, Version: document.Version, RejectionReason: document.RejectionReason, Details: make([]ExpenseDetailInfo, len(details))}
	for i, detail := range details {
		response.Details[i] = ExpenseDetailInfo{ID: detail.ExpenseDetailId, SubjectID: detail.SubjectId, ItemName: detail.ItemName, Quantity: detail.Quantity, Unit: detail.Unit, UnitPrice: detail.UnitPrice, TaxRateBps: detail.TaxRateBps, NetAmount: detail.NetAmount, TaxAmount: detail.TaxAmount, GrossAmount: detail.GrossAmount}
	}
	return response
}

func expenseDetailsFromRequest(c *core.WebContext, store *datastore.DataStore, req ExpenseCreateRequest) ([]*models.ExpenseDetail, error) {
	details := make([]*models.ExpenseDetail, len(req.Details))
	for i, input := range req.Details {
		if input.SubjectID <= 0 || strings.TrimSpace(input.ItemName) == "" {
			return nil, errExpenseAmountInvalid
		}
		var subject models.AccountingSubject
		found, err := store.Choose(req.EnterpriseID).NewSession(c).Where("subject_id = ? AND book_id = ? AND deleted = ?", input.SubjectID, req.BookID, false).Get(&subject)
		if err != nil {
			return nil, err
		}
		if !found || !subject.CanPost() {
			return nil, errExpenseAmountInvalid
		}
		detail := &models.ExpenseDetail{EnterpriseId: req.EnterpriseID, BookId: req.BookID, SubjectId: input.SubjectID, ItemName: strings.TrimSpace(input.ItemName), Quantity: input.Quantity, Unit: strings.TrimSpace(input.Unit), UnitPrice: input.UnitPrice, TaxRateBps: input.TaxRateBps}
		if err := detail.ApplyCalculatedAmounts(); err != nil {
			return nil, err
		}
		details[i] = detail
	}
	return details, nil
}

func loadExpenseDetails(sess datastore.DatabaseSession, documentID, enterpriseID, bookID int64) ([]*models.ExpenseDetail, error) {
	details := make([]*models.ExpenseDetail, 0)
	err := sess.Where("expense_document_id = ? AND enterprise_id = ? AND book_id = ?", documentID, enterpriseID, bookID).OrderBy("expense_detail_id ASC").Find(&details)
	return details, err
}

var errExpenseTransitionInvalid = fmt.Errorf("invalid expense transition")
var errExpenseAmountInvalid = fmt.Errorf("invalid expense amount")
