package models

import (
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEnterpriseModelsSyncAndConstraints(t *testing.T) {
	enterpriseType := reflect.TypeOf(Enterprise{})
	enterpriseCode, ok := enterpriseType.FieldByName("Code")
	require.True(t, ok)
	assert.Contains(t, enterpriseCode.Tag.Get("xorm"), "UQE_enterprise_code_deleted")
	_, ok = enterpriseType.FieldByName("Deleted")
	assert.True(t, ok)

	bookType := reflect.TypeOf(Book{})
	bookEnterpriseID, ok := bookType.FieldByName("EnterpriseId")
	require.True(t, ok)
	bookName, ok := bookType.FieldByName("Name")
	require.True(t, ok)
	assert.Contains(t, bookEnterpriseID.Tag.Get("xorm"), "UQE_book_enterprise_name_deleted")
	assert.Contains(t, bookName.Tag.Get("xorm"), "UQE_book_enterprise_name_deleted")
	fiscalMonth, ok := bookType.FieldByName("FiscalYearStartMonth")
	require.True(t, ok)
	require.Equal(t, reflect.Int8, fiscalMonth.Type.Kind())

	memberType := reflect.TypeOf(EnterpriseMember{})
	memberEnterpriseID, ok := memberType.FieldByName("EnterpriseId")
	require.True(t, ok)
	memberUID, ok := memberType.FieldByName("Uid")
	require.True(t, ok)
	assert.Contains(t, memberEnterpriseID.Tag.Get("xorm"), "UQE_enterprise_member_enterprise_uid_deleted")
	assert.Contains(t, memberUID.Tag.Get("xorm"), "UQE_enterprise_member_enterprise_uid_deleted")
	_, ok = memberType.FieldByName("Deleted")
	assert.True(t, ok)
}
