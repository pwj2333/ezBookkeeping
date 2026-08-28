package auth

import (
	"strings"

	"github.com/mayswind/ezbookkeeping/pkg/models"
)

// RolePermissions returns the built-in permissions for a role. Custom roles
// are represented by EnterpriseRolePermission rows and should be checked by
// the caller using HasPermission.
func RolePermissions(role string) map[string]models.EnterpriseDataScope {
	const own = models.ENTERPRISE_DATA_SCOPE_OWN
	const enterprise = models.ENTERPRISE_DATA_SCOPE_ENTERPRISE
	all := map[string]models.EnterpriseDataScope{
		"enterprise:read": enterprise, "book:read": enterprise,
		"expense:read": enterprise, "expense:create": enterprise,
		"expense:update": enterprise, "expense:delete": enterprise,
		"expense:approve": enterprise, "voucher:read": enterprise,
		"voucher:create": enterprise, "voucher:post": enterprise,
		"member:manage": enterprise, "role:manage": enterprise,
	}
	switch strings.ToLower(role) {
	case models.ENTERPRISE_ROLE_OWNER, models.ENTERPRISE_ROLE_ADMIN:
		return all
	case models.ENTERPRISE_ROLE_FINANCE_MANAGER:
		return map[string]models.EnterpriseDataScope{
			"enterprise:read": enterprise, "book:read": enterprise,
			"expense:read": enterprise, "expense:create": enterprise,
			"expense:update": enterprise, "expense:approve": enterprise,
			"voucher:read": enterprise, "voucher:create": enterprise,
			"voucher:post": enterprise, "member:manage": enterprise,
		}
	case models.ENTERPRISE_ROLE_ACCOUNTANT:
		return map[string]models.EnterpriseDataScope{
			"enterprise:read": own, "book:read": own,
			"expense:read": own, "expense:create": own,
			"expense:update": own, "voucher:read": own,
		}
	case models.ENTERPRISE_ROLE_CASHIER:
		return map[string]models.EnterpriseDataScope{
			"enterprise:read": own, "book:read": own,
			"expense:read": own, "expense:create": own,
		}
	case models.ENTERPRISE_ROLE_APPROVER, models.ENTERPRISE_ROLE_DEPARTMENT_MANAGER:
		return map[string]models.EnterpriseDataScope{
			"enterprise:read": enterprise, "book:read": enterprise,
			"expense:read": enterprise, "expense:approve": enterprise,
			"voucher:read": enterprise,
		}
	case models.ENTERPRISE_ROLE_EMPLOYEE:
		return map[string]models.EnterpriseDataScope{
			"enterprise:read": own, "book:read": own,
			"expense:read": own, "expense:create": own,
		}
	case models.ENTERPRISE_ROLE_VIEWER:
		return map[string]models.EnterpriseDataScope{
			"enterprise:read": enterprise, "book:read": enterprise,
			"expense:read": enterprise, "voucher:read": enterprise,
		}
	default:
		return nil
	}
}

// HasPermission checks a role permission and allows a narrower requested data
// scope than the role grants.
func HasPermission(role, permission string, requestedScope models.EnterpriseDataScope) bool {
	granted, ok := RolePermissions(role)[strings.ToLower(strings.TrimSpace(permission))]
	return ok && requestedScope <= granted
}

// Authorize applies membership state, role permission, and separation of
// duties for approval actions. A member cannot approve their own submission.
func Authorize(member *models.EnterpriseMember, permission string, requestedScope models.EnterpriseDataScope, submittedByUid int64) bool {
	if member == nil || member.Deleted || member.Status != models.ENTERPRISE_MEMBER_STATUS_ACTIVE {
		return false
	}
	if strings.HasSuffix(strings.ToLower(permission), ":approve") && submittedByUid != 0 && member.Uid == submittedByUid {
		return false
	}
	return HasPermission(member.Role, permission, requestedScope)
}
