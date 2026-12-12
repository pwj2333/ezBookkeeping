package api

import (
	"strings"
	"time"

	"github.com/mayswind/ezbookkeeping/pkg/core"
	"github.com/mayswind/ezbookkeeping/pkg/datastore"
	"github.com/mayswind/ezbookkeeping/pkg/errs"
	"github.com/mayswind/ezbookkeeping/pkg/models"
	"github.com/mayswind/ezbookkeeping/pkg/settings"
)

type ExpenseTemplatesApi struct{ ApiUsingConfig }

var ExpenseTemplates = &ExpenseTemplatesApi{ApiUsingConfig: ApiUsingConfig{container: settings.Container}}

type ExpenseTemplateCreateRequest struct {
	EnterpriseID int64                            `json:"enterprise_id"`
	BookID       int64                            `json:"book_id"`
	Name         string                           `json:"name"`
	SubjectID    int64                            `json:"subject_id"`
	Unit         string                           `json:"unit"`
	UnitPrice    int64                            `json:"unit_price"`
	TaxRateBps   int32                            `json:"tax_rate_bps"`
	Visibility   models.ExpenseTemplateVisibility `json:"visibility"`
}

type ExpenseTemplateUpdateRequest struct {
	ExpenseTemplateCreateRequest
	ID int64 `json:"id"`
}

type ExpenseTemplateDeleteRequest struct {
	EnterpriseID int64 `json:"enterprise_id"`
	BookID       int64 `json:"book_id"`
	ID           int64 `json:"id"`
}

type ExpenseTemplateInfo struct {
	ID           int64                            `json:"id"`
	EnterpriseID int64                            `json:"enterprise_id"`
	BookID       int64                            `json:"book_id"`
	Name         string                           `json:"name"`
	SubjectID    int64                            `json:"subject_id"`
	Unit         string                           `json:"unit"`
	UnitPrice    int64                            `json:"unit_price"`
	TaxRateBps   int32                            `json:"tax_rate_bps"`
	Visibility   models.ExpenseTemplateVisibility `json:"visibility"`
	OwnerUid     int64                            `json:"owner_uid"`
}

type ExpenseTemplateListResponse struct {
	Items []*ExpenseTemplateInfo `json:"items"`
}

func (a *ExpenseTemplatesApi) CreateHandler(c *core.WebContext) (any, *errs.Error) {
	var req ExpenseTemplateCreateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		return nil, errs.NewIncompleteOrIncorrectSubmissionError(err)
	}
	store, e := expenseStoreAndPermission(c, req.EnterpriseID, req.BookID, "expense:create")
	if e != nil {
		return nil, e
	}
	if err := validateExpenseTemplate(c, store, req); err != nil {
		return nil, err
	}
	if req.Visibility != models.EXPENSE_TEMPLATE_VISIBILITY_PRIVATE && req.Visibility != models.EXPENSE_TEMPLATE_VISIBILITY_ENTERPRISE {
		return nil, errs.ErrIncompleteOrIncorrectSubmission
	}
	uid := c.GetCurrentUid()
	now := time.Now().Unix()
	t := &models.ExpenseItemTemplate{EnterpriseId: req.EnterpriseID, BookId: req.BookID, OwnerUid: uid, Visibility: req.Visibility, Name: strings.TrimSpace(req.Name), SubjectId: req.SubjectID, Unit: strings.TrimSpace(req.Unit), UnitPrice: req.UnitPrice, TaxRateBps: req.TaxRateBps, CreatedUnixTime: now, UpdatedUnixTime: now}
	if _, err := store.Choose(req.EnterpriseID).NewSession(c).Insert(t); err != nil {
		return nil, errs.ErrOperationFailed
	}
	if _, err := store.Choose(req.EnterpriseID).NewSession(c).Insert(models.NewAuditLog(req.EnterpriseID, req.BookID, uid, c.ClientIP(), c.GetHeader("User-Agent"), models.AuditResourceExpense, "template_create", "", t.Name, models.AuditResultSuccess, "")); err != nil {
		return nil, errs.ErrOperationFailed
	}
	return expenseTemplateInfo(t), nil
}

func (a *ExpenseTemplatesApi) UpdateHandler(c *core.WebContext) (any, *errs.Error) {
	var req ExpenseTemplateUpdateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		return nil, errs.NewIncompleteOrIncorrectSubmissionError(err)
	}
	store, e := expenseStoreAndPermission(c, req.EnterpriseID, req.BookID, "expense:update")
	if e != nil {
		return nil, e
	}
	if req.ID <= 0 {
		return nil, errs.ErrIncompleteOrIncorrectSubmission
	}
	var t models.ExpenseItemTemplate
	sess := store.Choose(req.EnterpriseID).NewSession(c)
	found, err := sess.Where("expense_item_template_id = ? AND enterprise_id = ? AND book_id = ? AND deleted = ?", req.ID, req.EnterpriseID, req.BookID, false).Get(&t)
	if err != nil {
		return nil, errs.ErrOperationFailed
	}
	if !found {
		return nil, errs.ErrIncompleteOrIncorrectSubmission
	}
	if t.Visibility == models.EXPENSE_TEMPLATE_VISIBILITY_PRIVATE && t.OwnerUid != c.GetCurrentUid() {
		return nil, errs.ErrUnauthorizedAccess
	}
	if err := validateExpenseTemplate(c, store, req.ExpenseTemplateCreateRequest); err != nil {
		return nil, err
	}
	if req.Visibility != models.EXPENSE_TEMPLATE_VISIBILITY_PRIVATE && req.Visibility != models.EXPENSE_TEMPLATE_VISIBILITY_ENTERPRISE {
		return nil, errs.ErrIncompleteOrIncorrectSubmission
	}
	t.Name, t.SubjectId, t.Unit, t.UnitPrice, t.TaxRateBps, t.Visibility, t.UpdatedUnixTime = strings.TrimSpace(req.Name), req.SubjectID, strings.TrimSpace(req.Unit), req.UnitPrice, req.TaxRateBps, req.Visibility, time.Now().Unix()
	if _, err := sess.ID(t.ExpenseItemTemplateId).Cols("name", "subject_id", "unit", "unit_price", "tax_rate_bps", "visibility", "updated_unix_time").Update(&t); err != nil {
		return nil, errs.ErrOperationFailed
	}
	if _, err := sess.Insert(models.NewAuditLog(req.EnterpriseID, req.BookID, c.GetCurrentUid(), c.ClientIP(), c.GetHeader("User-Agent"), models.AuditResourceExpense, "template_update", "", t.Name, models.AuditResultSuccess, "")); err != nil {
		return nil, errs.ErrOperationFailed
	}
	return expenseTemplateInfo(&t), nil
}

func (a *ExpenseTemplatesApi) DeleteHandler(c *core.WebContext) (any, *errs.Error) {
	var req ExpenseTemplateDeleteRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		return nil, errs.NewIncompleteOrIncorrectSubmissionError(err)
	}
	store, e := expenseStoreAndPermission(c, req.EnterpriseID, req.BookID, "expense:update")
	if e != nil {
		return nil, e
	}
	var t models.ExpenseItemTemplate
	sess := store.Choose(req.EnterpriseID).NewSession(c)
	found, err := sess.Where("expense_item_template_id = ? AND enterprise_id = ? AND book_id = ? AND deleted = ?", req.ID, req.EnterpriseID, req.BookID, false).Get(&t)
	if err != nil {
		return nil, errs.ErrOperationFailed
	}
	if !found {
		return nil, errs.ErrIncompleteOrIncorrectSubmission
	}
	if t.Visibility == models.EXPENSE_TEMPLATE_VISIBILITY_PRIVATE && t.OwnerUid != c.GetCurrentUid() {
		return nil, errs.ErrUnauthorizedAccess
	}
	if _, err := sess.ID(t.ExpenseItemTemplateId).Cols("deleted", "deleted_unix_time", "updated_unix_time").Update(&models.ExpenseItemTemplate{Deleted: true, DeletedUnixTime: time.Now().Unix(), UpdatedUnixTime: time.Now().Unix()}); err != nil {
		return nil, errs.ErrOperationFailed
	}
	if _, err := sess.Insert(models.NewAuditLog(req.EnterpriseID, req.BookID, c.GetCurrentUid(), c.ClientIP(), c.GetHeader("User-Agent"), models.AuditResourceExpense, "template_delete", "", t.Name, models.AuditResultSuccess, "")); err != nil {
		return nil, errs.ErrOperationFailed
	}
	return map[string]bool{"deleted": true}, nil
}

func (a *ExpenseTemplatesApi) ListHandler(c *core.WebContext) (any, *errs.Error) {
	var req struct {
		EnterpriseID int64 `form:"enterprise_id"`
		BookID       int64 `form:"book_id"`
	}
	if err := c.ShouldBindQuery(&req); err != nil {
		return nil, errs.NewIncompleteOrIncorrectSubmissionError(err)
	}
	store, e := expenseStoreAndPermission(c, req.EnterpriseID, req.BookID, "expense:read")
	if e != nil {
		return nil, e
	}
	uid := c.GetCurrentUid()
	items := make([]*models.ExpenseItemTemplate, 0)
	if err := store.Choose(req.EnterpriseID).NewSession(c).Where("enterprise_id = ? AND book_id = ? AND deleted = ? AND (visibility = ? OR (visibility = ? AND owner_uid = ?))", req.EnterpriseID, req.BookID, false, models.EXPENSE_TEMPLATE_VISIBILITY_ENTERPRISE, models.EXPENSE_TEMPLATE_VISIBILITY_PRIVATE, uid).OrderBy("expense_item_template_id ASC").Find(&items); err != nil {
		return nil, errs.ErrOperationFailed
	}
	result := make([]*ExpenseTemplateInfo, len(items))
	for i, item := range items {
		result[i] = expenseTemplateInfo(item)
	}
	return &ExpenseTemplateListResponse{Items: result}, nil
}

func validateExpenseTemplate(c *core.WebContext, store *datastore.DataStore, req ExpenseTemplateCreateRequest) *errs.Error {
	if req.EnterpriseID <= 0 || req.BookID <= 0 || strings.TrimSpace(req.Name) == "" || req.SubjectID <= 0 || req.UnitPrice < 0 || req.TaxRateBps < 0 || req.TaxRateBps > 10000 {
		return errs.ErrIncompleteOrIncorrectSubmission
	}
	var subject models.AccountingSubject
	found, err := store.Choose(req.EnterpriseID).NewSession(c).Where("subject_id = ? AND book_id = ? AND deleted = ?", req.SubjectID, req.BookID, false).Get(&subject)
	if err != nil {
		return errs.ErrOperationFailed
	}
	if !found || !subject.CanPost() {
		return errs.ErrIncompleteOrIncorrectSubmission
	}
	return nil
}

func expenseTemplateInfo(t *models.ExpenseItemTemplate) *ExpenseTemplateInfo {
	return &ExpenseTemplateInfo{ID: t.ExpenseItemTemplateId, EnterpriseID: t.EnterpriseId, BookID: t.BookId, Name: t.Name, SubjectID: t.SubjectId, Unit: t.Unit, UnitPrice: t.UnitPrice, TaxRateBps: t.TaxRateBps, Visibility: t.Visibility, OwnerUid: t.OwnerUid}
}
