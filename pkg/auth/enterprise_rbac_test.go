package auth

import (
	"testing"

	"github.com/mayswind/ezbookkeeping/pkg/models"
	"github.com/stretchr/testify/assert"
)

func TestEnterpriseRBACMatrix(t *testing.T) {
	assert.True(t, HasPermission(models.ENTERPRISE_ROLE_ACCOUNTANT, "expense:create", models.ENTERPRISE_DATA_SCOPE_OWN))
	assert.False(t, HasPermission(models.ENTERPRISE_ROLE_ACCOUNTANT, "expense:approve", models.ENTERPRISE_DATA_SCOPE_OWN))
	assert.True(t, HasPermission(models.ENTERPRISE_ROLE_APPROVER, "expense:approve", models.ENTERPRISE_DATA_SCOPE_ENTERPRISE))
	assert.False(t, HasPermission(models.ENTERPRISE_ROLE_VIEWER, "expense:create", models.ENTERPRISE_DATA_SCOPE_ENTERPRISE))
}

func TestEnterpriseAuthorizeMembershipAndSeparationOfDuties(t *testing.T) {
	member := &models.EnterpriseMember{Uid: 7, Role: models.ENTERPRISE_ROLE_APPROVER, Status: models.ENTERPRISE_MEMBER_STATUS_ACTIVE}
	assert.True(t, Authorize(member, "expense:approve", models.ENTERPRISE_DATA_SCOPE_ENTERPRISE, 8))
	assert.False(t, Authorize(member, "expense:approve", models.ENTERPRISE_DATA_SCOPE_ENTERPRISE, 7))
	member.Status = models.ENTERPRISE_MEMBER_STATUS_DISABLED
	assert.False(t, Authorize(member, "expense:approve", models.ENTERPRISE_DATA_SCOPE_ENTERPRISE, 8))
}
