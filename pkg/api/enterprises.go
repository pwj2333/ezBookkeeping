package api

import (
	"sort"

	"xorm.io/xorm"

	"github.com/mayswind/ezbookkeeping/pkg/core"
	"github.com/mayswind/ezbookkeeping/pkg/datastore"
	"github.com/mayswind/ezbookkeeping/pkg/errs"
	"github.com/mayswind/ezbookkeeping/pkg/models"
	"github.com/mayswind/ezbookkeeping/pkg/settings"
)

// EnterpriseContextResponse is the authenticated user's selectable tenant
// context. Permissions are returned per enterprise because roles can differ
// between memberships.
type EnterpriseContextResponse struct {
	Enterprises []EnterpriseContextInfo `json:"enterprises"`
}

type EnterpriseContextInfo struct {
	ID          int64                `json:"id"`
	Name        string               `json:"name"`
	Books       []EnterpriseBookInfo `json:"books"`
	Permissions []string             `json:"permissions"`
}

type EnterpriseBookInfo struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Currency string `json:"currency"`
}

type EnterprisesApi struct{ ApiUsingConfig }

var EnterpriseContexts = &EnterprisesApi{ApiUsingConfig: ApiUsingConfig{container: settings.Container}}

// ContextHandler lists only active memberships, enterprises, and books. The
// client may select a returned scope, but cannot use this endpoint to elevate
// its permissions.
func (a *EnterprisesApi) ContextHandler(c *core.WebContext) (any, *errs.Error) {
	uid := c.GetCurrentUid()
	store := datastore.Container.UserStore
	if uid <= 0 || store == nil {
		return nil, errs.ErrUnauthorizedAccess
	}

	sess := store.Choose(uid).NewSession(c)
	members := make([]models.EnterpriseMember, 0)
	if err := sess.Where("uid = ? AND deleted = ? AND status = ?", uid, false, models.ENTERPRISE_MEMBER_STATUS_ACTIVE).Find(&members); err != nil {
		return nil, errs.ErrOperationFailed
	}
	if len(members) == 0 {
		return &EnterpriseContextResponse{Enterprises: []EnterpriseContextInfo{}}, nil
	}

	enterpriseIDs := make([]int64, 0, len(members))
	memberByEnterprise := make(map[int64]models.EnterpriseMember, len(members))
	for _, member := range members {
		if _, exists := memberByEnterprise[member.EnterpriseId]; exists {
			continue
		}
		enterpriseIDs = append(enterpriseIDs, member.EnterpriseId)
		memberByEnterprise[member.EnterpriseId] = member
	}

	enterprises := make([]models.Enterprise, 0, len(enterpriseIDs))
	if err := store.Choose(uid).NewSession(c).In("enterprise_id", enterpriseIDs).Where("deleted = ? AND status = ?", false, models.ENTERPRISE_STATUS_ACTIVE).Find(&enterprises); err != nil {
		return nil, errs.ErrOperationFailed
	}
	books := make([]models.Book, 0)
	if err := store.Choose(uid).NewSession(c).In("enterprise_id", enterpriseIDs).Where("deleted = ? AND status = ?", false, models.BOOK_STATUS_ACTIVE).Find(&books); err != nil {
		return nil, errs.ErrOperationFailed
	}
	booksByEnterprise := make(map[int64][]EnterpriseBookInfo, len(enterprises))
	for _, book := range books {
		booksByEnterprise[book.EnterpriseId] = append(booksByEnterprise[book.EnterpriseId], EnterpriseBookInfo{ID: book.BookId, Name: book.Name, Currency: book.Currency})
	}
	for enterpriseID := range booksByEnterprise {
		sort.Slice(booksByEnterprise[enterpriseID], func(i, j int) bool {
			return booksByEnterprise[enterpriseID][i].ID < booksByEnterprise[enterpriseID][j].ID
		})
	}

	result := make([]EnterpriseContextInfo, 0, len(enterprises))
	for _, enterprise := range enterprises {
		permissions, err := enterprisePermissions(store.Choose(uid).NewSession(c), enterprise.EnterpriseId, memberByEnterprise[enterprise.EnterpriseId].Role)
		if err != nil {
			return nil, errs.ErrOperationFailed
		}
		result = append(result, EnterpriseContextInfo{ID: enterprise.EnterpriseId, Name: enterprise.Name, Books: booksByEnterprise[enterprise.EnterpriseId], Permissions: permissions})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].ID < result[j].ID })
	return &EnterpriseContextResponse{Enterprises: result}, nil
}

func enterprisePermissions(sess *xorm.Session, enterpriseID int64, roleCode string) ([]string, error) {
	roles := make([]models.EnterpriseRole, 0)
	if err := sess.Where("(enterprise_id = 0 OR enterprise_id = ?) AND code = ? AND deleted = ?", enterpriseID, roleCode, false).Find(&roles); err != nil {
		return nil, err
	}
	roleIDs := make([]int64, 0, len(roles))
	for _, role := range roles {
		roleIDs = append(roleIDs, role.EnterpriseRoleId)
	}
	permissions := make([]models.EnterpriseRolePermission, 0)
	if len(roleIDs) > 0 {
		if err := sess.In("role_id", roleIDs).Find(&permissions); err != nil {
			return nil, err
		}
	}
	set := make(map[string]struct{}, len(permissions))
	for _, permission := range permissions {
		if permission.Scope != models.ENTERPRISE_DATA_SCOPE_NONE && permission.Permission != "" {
			set[permission.Permission] = struct{}{}
		}
	}
	if len(set) == 0 {
		for _, permission := range builtinEnterprisePermissions(roleCode) {
			set[permission] = struct{}{}
		}
	}
	result := make([]string, 0, len(set))
	for permission := range set {
		result = append(result, permission)
	}
	sort.Strings(result)
	return result, nil
}

// Built-in permissions are the compatibility fallback for databases created
// before enterprise role rows were seeded. New custom role rows take priority.
func builtinEnterprisePermissions(role string) []string {
	const read = "enterprise:read"
	switch role {
	case models.ENTERPRISE_ROLE_OWNER, models.ENTERPRISE_ROLE_ADMIN:
		return []string{read, "member:manage", "role:manage", "expense:read", "expense:create", "expense:update", "expense:approve", "expense:void", "voucher:read", "voucher:create", "voucher:post", "period:close", "period:reopen", "audit:read"}
	case models.ENTERPRISE_ROLE_FINANCE_MANAGER:
		return []string{read, "expense:read", "expense:approve", "expense:void", "voucher:read", "voucher:create", "voucher:post", "period:close", "period:reopen", "audit:read"}
	case models.ENTERPRISE_ROLE_ACCOUNTANT:
		return []string{read, "expense:read", "expense:create", "expense:update", "voucher:read", "voucher:create"}
	case models.ENTERPRISE_ROLE_CASHIER:
		return []string{read, "expense:read", "expense:create", "expense:update"}
	case models.ENTERPRISE_ROLE_APPROVER, models.ENTERPRISE_ROLE_DEPARTMENT_MANAGER:
		return []string{read, "expense:read", "expense:approve"}
	case models.ENTERPRISE_ROLE_EMPLOYEE:
		return []string{read, "expense:read", "expense:create", "expense:update"}
	case models.ENTERPRISE_ROLE_VIEWER:
		return []string{read, "expense:read", "voucher:read", "audit:read"}
	default:
		return nil
	}
}
