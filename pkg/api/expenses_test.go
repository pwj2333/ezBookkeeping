package api

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mayswind/ezbookkeeping/pkg/core"
	"github.com/mayswind/ezbookkeeping/pkg/datastore"
	"github.com/mayswind/ezbookkeeping/pkg/models"
)

func TestExpenseCreateRecalculatesAmountsAndSubmitLocksDraft(t *testing.T) {
	store := setupExpenseStore(t)
	create := ExpenseCreateRequest{EnterpriseID: 1, BookID: 10, ExpenseDate: 1767355200, Details: []ExpenseDetailRequest{{SubjectID: 100, ItemName: "Office", Quantity: 2, Unit: "item", UnitPrice: 500, TaxRateBps: 1000}}}
	ctx := newJSONContext(7, create)
	response, apiErr := Expenses.CreateHandler(ctx)
	require.Nil(t, apiErr)
	created := response.(*ExpenseDocumentInfo)
	assert.Equal(t, int64(1100), created.TotalAmount)
	assert.Equal(t, models.EXPENSE_DOCUMENT_STATUS_DRAFT, created.Status)
	assert.Equal(t, int64(1000), created.Details[0].NetAmount)
	assert.Equal(t, int64(100), created.Details[0].TaxAmount)
	assert.Equal(t, int64(1100), created.Details[0].GrossAmount)

	submit := ExpenseTransitionRequest{EnterpriseID: 1, BookID: 10, ID: created.ID, Version: created.Version}
	response, apiErr = Expenses.SubmitHandler(newJSONContext(7, submit))
	require.Nil(t, apiErr)
	submitted := response.(*ExpenseDocumentInfo)
	assert.Equal(t, models.EXPENSE_DOCUMENT_STATUS_SUBMITTED, submitted.Status)
	assert.Equal(t, created.Version+1, submitted.Version)

	var stored models.ExpenseDocument
	found, err := store.Choose(1).NewSession(core.NewNullContext()).ID(created.ID).Get(&stored)
	require.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, models.EXPENSE_DOCUMENT_STATUS_SUBMITTED, stored.Status)
}

func TestExpenseRejectsUnauthorizedScopeAndCreatorSelfApproval(t *testing.T) {
	setupExpenseStore(t)
	create := ExpenseCreateRequest{EnterpriseID: 2, BookID: 20, ExpenseDate: 1767355200, Details: []ExpenseDetailRequest{{SubjectID: 100, ItemName: "Office", Quantity: 1, Unit: "item", UnitPrice: 100, TaxRateBps: 0}}}
	_, apiErr := Expenses.CreateHandler(newJSONContext(7, create))
	require.NotNil(t, apiErr)

	create.EnterpriseID, create.BookID = 1, 10
	response, apiErr := Expenses.CreateHandler(newJSONContext(7, create))
	require.Nil(t, apiErr)
	doc := response.(*ExpenseDocumentInfo)
	_, apiErr = Expenses.SubmitHandler(newJSONContext(7, ExpenseTransitionRequest{EnterpriseID: 1, BookID: 10, ID: doc.ID, Version: doc.Version}))
	require.Nil(t, apiErr)
	_, apiErr = Expenses.ApproveHandler(newJSONContext(7, ExpenseTransitionRequest{EnterpriseID: 1, BookID: 10, ID: doc.ID, Version: doc.Version + 1}))
	require.NotNil(t, apiErr)
}

func TestExpenseCreateRejectsTotalAmountOverflow(t *testing.T) {
	setupExpenseStore(t)
	create := ExpenseCreateRequest{EnterpriseID: 1, BookID: 10, ExpenseDate: 1767355200, Details: []ExpenseDetailRequest{
		{SubjectID: 100, ItemName: "Large 1", Quantity: 1, Unit: "item", UnitPrice: math.MaxInt64, TaxRateBps: 0},
		{SubjectID: 100, ItemName: "Large 2", Quantity: 1, Unit: "item", UnitPrice: 1, TaxRateBps: 0},
	}}

	response, apiErr := Expenses.CreateHandler(newJSONContext(7, create))
	assert.Nil(t, response)
	require.NotNil(t, apiErr)
}

func TestExpenseRejectRequiresReasonAndVoidUsesVersion(t *testing.T) {
	setupExpenseStore(t)
	create := ExpenseCreateRequest{EnterpriseID: 1, BookID: 10, ExpenseDate: 1767355200, Details: []ExpenseDetailRequest{{SubjectID: 100, ItemName: "Office", Quantity: 1, Unit: "item", UnitPrice: 100, TaxRateBps: 0}}}
	createdResponse, apiErr := Expenses.CreateHandler(newJSONContext(7, create))
	require.Nil(t, apiErr)
	created := createdResponse.(*ExpenseDocumentInfo)

	submittedResponse, apiErr := Expenses.SubmitHandler(newJSONContext(7, ExpenseTransitionRequest{EnterpriseID: 1, BookID: 10, ID: created.ID, Version: created.Version}))
	require.Nil(t, apiErr)
	submitted := submittedResponse.(*ExpenseDocumentInfo)

	_, apiErr = Expenses.RejectHandler(newJSONContext(8, ExpenseRejectRequest{ExpenseTransitionRequest: ExpenseTransitionRequest{EnterpriseID: 1, BookID: 10, ID: submitted.ID, Version: submitted.Version}}))
	require.NotNil(t, apiErr)

	rejectedResponse, apiErr := Expenses.RejectHandler(newJSONContext(8, ExpenseRejectRequest{ExpenseTransitionRequest: ExpenseTransitionRequest{EnterpriseID: 1, BookID: 10, ID: submitted.ID, Version: submitted.Version}, RejectionReason: "Please attach the invoice"}))
	require.Nil(t, apiErr)
	rejected := rejectedResponse.(*ExpenseDocumentInfo)
	assert.Equal(t, models.EXPENSE_DOCUMENT_STATUS_REJECTED, rejected.Status)
	assert.Equal(t, submitted.Version+1, rejected.Version)

	voidedResponse, apiErr := Expenses.VoidHandler(newJSONContext(7, ExpenseTransitionRequest{EnterpriseID: 1, BookID: 10, ID: rejected.ID, Version: rejected.Version}))
	require.Nil(t, apiErr)
	voided := voidedResponse.(*ExpenseDocumentInfo)
	assert.Equal(t, models.EXPENSE_DOCUMENT_STATUS_VOIDED, voided.Status)
	assert.Equal(t, rejected.Version+1, voided.Version)

	_, apiErr = Expenses.VoidHandler(newJSONContext(7, ExpenseTransitionRequest{EnterpriseID: 1, BookID: 10, ID: voided.ID, Version: voided.Version}))
	require.NotNil(t, apiErr)
}

func TestExpenseUpdateGetAndListRespectWorkflowAndScope(t *testing.T) {
	setupExpenseStore(t)
	create := ExpenseCreateRequest{EnterpriseID: 1, BookID: 10, ExpenseDate: 1767355200, Details: []ExpenseDetailRequest{{SubjectID: 100, ItemName: "Office", Quantity: 1, Unit: "item", UnitPrice: 100, TaxRateBps: 0}}}
	createdResponse, apiErr := Expenses.CreateHandler(newJSONContext(7, create))
	require.Nil(t, apiErr)
	created := createdResponse.(*ExpenseDocumentInfo)

	updatedResponse, apiErr := Expenses.UpdateHandler(newJSONContext(7, ExpenseUpdateRequest{
		ID: created.ID, Version: created.Version, ExpenseCreateRequest: ExpenseCreateRequest{EnterpriseID: 1, BookID: 10, ExpenseDate: 1767441600, Details: []ExpenseDetailRequest{{SubjectID: 100, ItemName: "Updated Office", Quantity: 2, Unit: "box", UnitPrice: 250, TaxRateBps: 1000}}},
	}))
	require.Nil(t, apiErr)
	updated := updatedResponse.(*ExpenseDocumentInfo)
	assert.Equal(t, int64(550), updated.TotalAmount)
	assert.Equal(t, int64(550), updated.Details[0].GrossAmount)
	assert.Equal(t, created.Version+1, updated.Version)

	getResponse, apiErr := Expenses.GetHandler(newReportContext(fmt.Sprintf("enterprise_id=1&book_id=10&id=%d", updated.ID), 7))
	require.Nil(t, apiErr)
	got := getResponse.(*ExpenseDocumentInfo)
	assert.Equal(t, updated.Version, got.Version)
	assert.Equal(t, "Updated Office", got.Details[0].ItemName)

	listResponse, apiErr := Expenses.ListHandler(newReportContext("enterprise_id=1&book_id=10", 7))
	require.Nil(t, apiErr)
	list := listResponse.(*ExpenseListResponse)
	require.Len(t, list.Items, 1)
	assert.Equal(t, updated.ID, list.Items[0].ID)

	submittedResponse, apiErr := Expenses.SubmitHandler(newJSONContext(7, ExpenseTransitionRequest{EnterpriseID: 1, BookID: 10, ID: updated.ID, Version: updated.Version}))
	require.Nil(t, apiErr)
	_, apiErr = Expenses.UpdateHandler(newJSONContext(7, ExpenseUpdateRequest{ID: updated.ID, Version: submittedResponse.(*ExpenseDocumentInfo).Version, ExpenseCreateRequest: create}))
	require.NotNil(t, apiErr)
	approvedResponse, apiErr := Expenses.ApproveHandler(newJSONContext(8, ExpenseTransitionRequest{EnterpriseID: 1, BookID: 10, ID: updated.ID, Version: submittedResponse.(*ExpenseDocumentInfo).Version}))
	require.Nil(t, apiErr)
	_, apiErr = Expenses.UpdateHandler(newJSONContext(7, ExpenseUpdateRequest{ID: updated.ID, Version: approvedResponse.(*ExpenseDocumentInfo).Version, ExpenseCreateRequest: create}))
	require.NotNil(t, apiErr)
}

func newJSONContext(uid int64, value any) *core.WebContext {
	ctx := newReportContext("", uid)
	ctx.Request.Method = "POST"
	body, _ := json.Marshal(value)
	ctx.Request.Body = io.NopCloser(strings.NewReader(string(body)))
	ctx.Request.Header.Set("Content-Type", "application/json")
	return ctx
}

func setupExpenseStore(t *testing.T) *datastore.DataStore {
	store := setupEnterpriseContextStore(t)
	if err := store.SyncStructs(new(models.AccountingSubject), new(models.ExpenseDocument), new(models.ExpenseDetail), new(models.AuditLog)); err != nil {
		require.NoError(t, err)
	}
	_, err := store.Choose(1).NewSession(core.NewNullContext()).Insert(
		&models.Book{BookId: 20, EnterpriseId: 2, Name: "Other", Currency: "CNY", FiscalYearStartMonth: 1, AccountingStandard: "CAS", Status: models.BOOK_STATUS_ACTIVE},
		&models.EnterpriseMember{EnterpriseMemberId: 3, EnterpriseId: 1, Uid: 8, Role: models.ENTERPRISE_ROLE_APPROVER, Status: models.ENTERPRISE_MEMBER_STATUS_ACTIVE, JoinedUnixTime: 1},
		&models.AccountingSubject{SubjectId: 100, BookId: 10, Code: "6601", Name: "Expense", Direction: models.SUBJECT_DIRECTION_DEBIT, Class: models.SUBJECT_CLASS_EXPENSE, IsLeaf: true, AllowPosting: true, Status: models.ACCOUNTING_SUBJECT_STATUS_ACTIVE},
	)
	require.NoError(t, err)
	return store
}
