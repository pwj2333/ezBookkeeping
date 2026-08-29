package api

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mayswind/ezbookkeeping/pkg/models"
)

func TestEnterpriseMembersManagement(t *testing.T) {
	store := setupEnterpriseContextStore(t)
	if err := store.SyncStructs(new(models.AuditLog)); err != nil {
		t.Skip("sqlite integration tests require CGO_ENABLED=1")
	}

	resp, apiErr := EnterpriseMembers.ListHandler(newReportContext("enterprise_id=1", 7))
	require.Nil(t, apiErr)
	assert.Len(t, resp.(*EnterpriseMemberListResponse).Items, 1)

	created, apiErr := EnterpriseMembers.AddHandler(newJSONContext(7, EnterpriseMemberAddRequest{EnterpriseID: 1, Uid: 8, Role: models.ENTERPRISE_ROLE_ACCOUNTANT}))
	require.Nil(t, apiErr)
	assert.Equal(t, int64(8), created.(*EnterpriseMemberInfo).Uid)

	updated, apiErr := EnterpriseMembers.UpdateHandler(newJSONContext(7, EnterpriseMemberUpdateRequest{EnterpriseID: 1, Uid: 8, Role: models.ENTERPRISE_ROLE_VIEWER, Status: models.ENTERPRISE_MEMBER_STATUS_DISABLED}))
	require.Nil(t, apiErr)
	assert.Equal(t, models.ENTERPRISE_MEMBER_STATUS_DISABLED, updated.(*EnterpriseMemberInfo).Status)

	_, apiErr = EnterpriseMembers.ListHandler(newReportContext("enterprise_id=1", 8))
	assert.NotNil(t, apiErr, "disabled members cannot access enterprise data")

	_, apiErr = EnterpriseMembers.RemoveHandler(newJSONContext(7, EnterpriseMemberDeleteRequest{EnterpriseID: 1, Uid: 8}))
	require.Nil(t, apiErr)
	var member models.EnterpriseMember
	found, err := store.Choose(1).NewSession(newReportContext("", 7)).Where("enterprise_id = ? AND uid = ?", 1, 8).Get(&member)
	require.NoError(t, err)
	assert.True(t, found)
	assert.True(t, member.Deleted)
}

func TestEnterpriseMembersRequireManagePermissionAndScope(t *testing.T) {
	setupEnterpriseContextStore(t)
	_, apiErr := EnterpriseMembers.AddHandler(newJSONContext(8, EnterpriseMemberAddRequest{EnterpriseID: 1, Uid: 9, Role: models.ENTERPRISE_ROLE_VIEWER}))
	assert.NotNil(t, apiErr)
	_, apiErr = EnterpriseMembers.ListHandler(newReportContext("enterprise_id=2", 7))
	assert.NotNil(t, apiErr)
}
