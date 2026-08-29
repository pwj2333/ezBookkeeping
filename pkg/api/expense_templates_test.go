package api

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mayswind/ezbookkeeping/pkg/models"
)

func TestExpenseTemplateCRUDVisibilityAndScope(t *testing.T) {
	store := setupExpenseStore(t)
	if err := store.SyncStructs(new(models.ExpenseItemTemplate)); err != nil {
		t.Skip("sqlite integration tests require CGO_ENABLED=1")
	}
	created, apiErr := ExpenseTemplates.CreateHandler(newJSONContext(7, ExpenseTemplateCreateRequest{EnterpriseID: 1, BookID: 10, Name: "Office", SubjectID: 100, Unit: "item", UnitPrice: 500, TaxRateBps: 1300, Visibility: models.EXPENSE_TEMPLATE_VISIBILITY_PRIVATE}))
	require.Nil(t, apiErr)
	item := created.(*ExpenseTemplateInfo)
	assert.Equal(t, int64(500), item.UnitPrice)

	list, apiErr := ExpenseTemplates.ListHandler(newReportContext("enterprise_id=1&book_id=10", 7))
	require.Nil(t, apiErr)
	assert.Len(t, list.(*ExpenseTemplateListResponse).Items, 1)
	_, apiErr = ExpenseTemplates.CreateHandler(newJSONContext(7, ExpenseTemplateCreateRequest{EnterpriseID: 1, BookID: 10, Name: "Shared", SubjectID: 100, Unit: "item", UnitPrice: 600, Visibility: models.EXPENSE_TEMPLATE_VISIBILITY_ENTERPRISE}))
	require.Nil(t, apiErr)
	list, apiErr = ExpenseTemplates.ListHandler(newReportContext("enterprise_id=1&book_id=10", 8))
	require.Nil(t, apiErr)
	assert.Len(t, list.(*ExpenseTemplateListResponse).Items, 1)

	_, apiErr = ExpenseTemplates.ListHandler(newReportContext("enterprise_id=2&book_id=20", 7))
	require.NotNil(t, apiErr)
	_, apiErr = ExpenseTemplates.UpdateHandler(newJSONContext(8, ExpenseTemplateUpdateRequest{ID: item.ID, ExpenseTemplateCreateRequest: ExpenseTemplateCreateRequest{EnterpriseID: 1, BookID: 10, Name: "Nope", SubjectID: 100, Unit: "item", UnitPrice: 1, TaxRateBps: 0, Visibility: models.EXPENSE_TEMPLATE_VISIBILITY_PRIVATE}}))
	require.NotNil(t, apiErr)

	_, apiErr = ExpenseTemplates.DeleteHandler(newJSONContext(7, ExpenseTemplateDeleteRequest{ID: item.ID, EnterpriseID: 1, BookID: 10}))
	require.Nil(t, apiErr)
	list, apiErr = ExpenseTemplates.ListHandler(newReportContext("enterprise_id=1&book_id=10", 7))
	require.Nil(t, apiErr)
	assert.Empty(t, list.(*ExpenseTemplateListResponse).Items)
}

func TestExpenseTemplateRejectsInvalidSubject(t *testing.T) {
	store := setupExpenseStore(t)
	if err := store.SyncStructs(new(models.ExpenseItemTemplate)); err != nil {
		t.Skip("sqlite integration tests require CGO_ENABLED=1")
	}
	_, apiErr := ExpenseTemplates.CreateHandler(newJSONContext(7, ExpenseTemplateCreateRequest{EnterpriseID: 1, BookID: 10, Name: "Bad", SubjectID: 999, Unit: "item", UnitPrice: 1}))
	require.NotNil(t, apiErr)
}
