package api

import (
	"fmt"
	"strings"
	"time"

	"github.com/mayswind/ezbookkeeping/pkg/core"
	"github.com/mayswind/ezbookkeeping/pkg/datastore"
	"github.com/mayswind/ezbookkeeping/pkg/errs"
	"github.com/mayswind/ezbookkeeping/pkg/models"
	"github.com/mayswind/ezbookkeeping/pkg/settings"
)

type EnterpriseMembersApi struct{ ApiUsingConfig }

var EnterpriseMembers = &EnterpriseMembersApi{ApiUsingConfig: ApiUsingConfig{container: settings.Container}}

type EnterpriseMemberAddRequest struct {
	EnterpriseID int64  `json:"enterprise_id"`
	Uid          int64  `json:"uid"`
	Role         string `json:"role"`
}

type EnterpriseMemberUpdateRequest struct {
	EnterpriseID int64                         `json:"enterprise_id"`
	Uid          int64                         `json:"uid"`
	Role         string                        `json:"role"`
	Status       models.EnterpriseMemberStatus `json:"status"`
}

type EnterpriseMemberDeleteRequest struct {
	EnterpriseID int64 `json:"enterprise_id"`
	Uid          int64 `json:"uid"`
}

type EnterpriseMemberInfo struct {
	ID             int64                         `json:"id"`
	EnterpriseID   int64                         `json:"enterprise_id"`
	Uid            int64                         `json:"uid"`
	Role           string                        `json:"role"`
	Status         models.EnterpriseMemberStatus `json:"status"`
	JoinedUnixTime int64                         `json:"joined_unix_time"`
}

type EnterpriseMemberListResponse struct {
	Items []*EnterpriseMemberInfo `json:"items"`
}

func (a *EnterpriseMembersApi) ListHandler(c *core.WebContext) (any, *errs.Error) {
	var req struct {
		EnterpriseID int64 `form:"enterprise_id"`
	}
	if err := c.ShouldBindQuery(&req); err != nil || req.EnterpriseID <= 0 {
		return nil, errs.ErrIncompleteOrIncorrectSubmission
	}
	store, e := enterpriseManageStore(c, req.EnterpriseID)
	if e != nil {
		return nil, e
	}
	items := make([]*models.EnterpriseMember, 0)
	if err := store.Choose(req.EnterpriseID).NewSession(c).Where("enterprise_id = ? AND deleted = ?", req.EnterpriseID, false).OrderBy("enterprise_member_id ASC").Find(&items); err != nil {
		return nil, errs.ErrOperationFailed
	}
	result := make([]*EnterpriseMemberInfo, len(items))
	for i, item := range items {
		result[i] = enterpriseMemberInfo(item)
	}
	return &EnterpriseMemberListResponse{Items: result}, nil
}

func (a *EnterpriseMembersApi) AddHandler(c *core.WebContext) (any, *errs.Error) {
	var req EnterpriseMemberAddRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		return nil, errs.NewIncompleteOrIncorrectSubmissionError(err)
	}
	store, e := enterpriseManageStore(c, req.EnterpriseID)
	if e != nil {
		return nil, e
	}
	if req.Uid <= 0 {
		return nil, errs.ErrIncompleteOrIncorrectSubmission
	}
	role, ok := normalizeMemberRole(req.Role)
	if !ok || !memberRoleExists(store, c, req.EnterpriseID, role) {
		return nil, errs.ErrIncompleteOrIncorrectSubmission
	}
	sess := store.Choose(req.EnterpriseID).NewSession(c)
	var existing models.EnterpriseMember
	found, err := sess.Where("enterprise_id = ? AND uid = ?", req.EnterpriseID, req.Uid).OrderBy("enterprise_member_id DESC").Get(&existing)
	if err != nil {
		return nil, errs.ErrOperationFailed
	}
	now := time.Now().Unix()
	if found && !existing.Deleted {
		return nil, errs.ErrIncompleteOrIncorrectSubmission
	}
	if found {
		existing.Role, existing.Status, existing.Deleted, existing.DeletedUnixTime, existing.UpdatedUnixTime = role, models.ENTERPRISE_MEMBER_STATUS_ACTIVE, false, 0, now
		if _, err := sess.ID(existing.EnterpriseMemberId).Cols("role", "status", "deleted", "deleted_unix_time", "updated_unix_time").Update(&existing); err != nil {
			return nil, errs.ErrOperationFailed
		}
	} else {
		existing = models.EnterpriseMember{EnterpriseId: req.EnterpriseID, Uid: req.Uid, Role: role, Status: models.ENTERPRISE_MEMBER_STATUS_ACTIVE, JoinedUnixTime: now, CreatedUnixTime: now, UpdatedUnixTime: now}
		if _, err := sess.Insert(&existing); err != nil {
			return nil, errs.ErrOperationFailed
		}
	}
	if err := writeMemberAudit(sess, c, req.EnterpriseID, "member_add", existing.Uid, role); err != nil {
		return nil, errs.ErrOperationFailed
	}
	return enterpriseMemberInfo(&existing), nil
}

func (a *EnterpriseMembersApi) UpdateHandler(c *core.WebContext) (any, *errs.Error) {
	var req EnterpriseMemberUpdateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		return nil, errs.NewIncompleteOrIncorrectSubmissionError(err)
	}
	store, e := enterpriseManageStore(c, req.EnterpriseID)
	if e != nil {
		return nil, e
	}
	if req.Uid <= 0 || (req.Status != models.ENTERPRISE_MEMBER_STATUS_ACTIVE && req.Status != models.ENTERPRISE_MEMBER_STATUS_DISABLED) {
		return nil, errs.ErrIncompleteOrIncorrectSubmission
	}
	role, ok := normalizeMemberRole(req.Role)
	if !ok || !memberRoleExists(store, c, req.EnterpriseID, role) {
		return nil, errs.ErrIncompleteOrIncorrectSubmission
	}
	sess := store.Choose(req.EnterpriseID).NewSession(c)
	var member models.EnterpriseMember
	found, err := sess.Where("enterprise_id = ? AND uid = ? AND deleted = ?", req.EnterpriseID, req.Uid, false).Get(&member)
	if err != nil {
		return nil, errs.ErrOperationFailed
	}
	if !found {
		return nil, errs.ErrIncompleteOrIncorrectSubmission
	}
	if member.Role == models.ENTERPRISE_ROLE_OWNER && (role != models.ENTERPRISE_ROLE_OWNER || req.Status != models.ENTERPRISE_MEMBER_STATUS_ACTIVE) && !hasAnotherActiveOwner(sess, req.EnterpriseID, member.Uid) {
		return nil, errs.ErrIncompleteOrIncorrectSubmission
	}
	member.Role, member.Status, member.UpdatedUnixTime = role, req.Status, time.Now().Unix()
	if _, err := sess.ID(member.EnterpriseMemberId).Cols("role", "status", "updated_unix_time").Update(&member); err != nil {
		return nil, errs.ErrOperationFailed
	}
	if err := writeMemberAudit(sess, c, req.EnterpriseID, "member_update", member.Uid, role); err != nil {
		return nil, errs.ErrOperationFailed
	}
	return enterpriseMemberInfo(&member), nil
}

func (a *EnterpriseMembersApi) RemoveHandler(c *core.WebContext) (any, *errs.Error) {
	var req EnterpriseMemberDeleteRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		return nil, errs.NewIncompleteOrIncorrectSubmissionError(err)
	}
	store, e := enterpriseManageStore(c, req.EnterpriseID)
	if e != nil {
		return nil, e
	}
	if req.Uid <= 0 {
		return nil, errs.ErrIncompleteOrIncorrectSubmission
	}
	sess := store.Choose(req.EnterpriseID).NewSession(c)
	var member models.EnterpriseMember
	found, err := sess.Where("enterprise_id = ? AND uid = ? AND deleted = ?", req.EnterpriseID, req.Uid, false).Get(&member)
	if err != nil {
		return nil, errs.ErrOperationFailed
	}
	if !found {
		return nil, errs.ErrIncompleteOrIncorrectSubmission
	}
	if member.Role == models.ENTERPRISE_ROLE_OWNER && !hasAnotherActiveOwner(sess, req.EnterpriseID, member.Uid) {
		return nil, errs.ErrIncompleteOrIncorrectSubmission
	}
	now := time.Now().Unix()
	if _, err := sess.ID(member.EnterpriseMemberId).Cols("deleted", "deleted_unix_time", "updated_unix_time").Update(&models.EnterpriseMember{Deleted: true, DeletedUnixTime: now, UpdatedUnixTime: now}); err != nil {
		return nil, errs.ErrOperationFailed
	}
	if err := writeMemberAudit(sess, c, req.EnterpriseID, "member_remove", member.Uid, member.Role); err != nil {
		return nil, errs.ErrOperationFailed
	}
	return map[string]bool{"deleted": true}, nil
}

func enterpriseManageStore(c *core.WebContext, enterpriseID int64) (*datastore.DataStore, *errs.Error) {
	if enterpriseID <= 0 || c.GetCurrentUid() <= 0 || datastore.Container.UserStore == nil {
		return nil, errs.ErrUnauthorizedAccess
	}
	store := datastore.Container.UserStore
	sess := store.Choose(enterpriseID).NewSession(c)
	ok, err := datastore.ValidateEnterpriseScope(sess, c.GetCurrentUid(), core.EnterpriseScope{EnterpriseId: enterpriseID})
	if err != nil {
		return nil, errs.ErrOperationFailed
	}
	if !ok {
		return nil, errs.ErrUnauthorizedAccess
	}
	var member models.EnterpriseMember
	found, err := store.Choose(enterpriseID).NewSession(c).Where("enterprise_id = ? AND uid = ? AND deleted = ? AND status = ?", enterpriseID, c.GetCurrentUid(), false, models.ENTERPRISE_MEMBER_STATUS_ACTIVE).Get(&member)
	if err != nil {
		return nil, errs.ErrOperationFailed
	}
	if !found || !memberHasPermission(store, c, enterpriseID, member.Role, "member:manage") {
		return nil, errs.ErrUnauthorizedAccess
	}
	return store, nil
}

func memberHasPermission(store *datastore.DataStore, c *core.WebContext, enterpriseID int64, role, permission string) bool {
	permissions, err := enterprisePermissions(store.Choose(enterpriseID).NewSession(c), enterpriseID, role)
	if err != nil {
		return false
	}
	for _, candidate := range permissions {
		if candidate == permission {
			return true
		}
	}
	return false
}

func normalizeMemberRole(role string) (string, bool) {
	role = strings.ToLower(strings.TrimSpace(role))
	if len(role) == 0 || len(role) > 64 {
		return "", false
	}
	return role, true
}

func memberRoleExists(store *datastore.DataStore, c *core.WebContext, enterpriseID int64, role string) bool {
	for _, builtin := range []string{models.ENTERPRISE_ROLE_OWNER, models.ENTERPRISE_ROLE_ADMIN, models.ENTERPRISE_ROLE_FINANCE_MANAGER, models.ENTERPRISE_ROLE_ACCOUNTANT, models.ENTERPRISE_ROLE_CASHIER, models.ENTERPRISE_ROLE_APPROVER, models.ENTERPRISE_ROLE_DEPARTMENT_MANAGER, models.ENTERPRISE_ROLE_EMPLOYEE, models.ENTERPRISE_ROLE_VIEWER} {
		if role == builtin {
			return true
		}
	}
	var custom models.EnterpriseRole
	found, err := store.Choose(enterpriseID).NewSession(c).Where("enterprise_id = ? AND code = ? AND deleted = ?", enterpriseID, role, false).Get(&custom)
	return err == nil && found
}

func hasAnotherActiveOwner(sess datastore.DatabaseSession, enterpriseID, uid int64) bool {
	var count int64
	count, err := sess.Where("enterprise_id = ? AND uid != ? AND role = ? AND status = ? AND deleted = ?", enterpriseID, uid, models.ENTERPRISE_ROLE_OWNER, models.ENTERPRISE_MEMBER_STATUS_ACTIVE, false).Count(new(models.EnterpriseMember))
	return err == nil && count > 0
}

func writeMemberAudit(sess datastore.DatabaseSession, c *core.WebContext, enterpriseID int64, action string, uid int64, role string) error {
	_, err := sess.Insert(models.NewAuditLog(enterpriseID, 0, c.GetCurrentUid(), c.ClientIP(), c.GetHeader("User-Agent"), models.AuditResourceMember, action, "", strings.TrimSpace(role)+":"+fmt.Sprint(uid), models.AuditResultSuccess, ""))
	return err
}

func enterpriseMemberInfo(m *models.EnterpriseMember) *EnterpriseMemberInfo {
	return &EnterpriseMemberInfo{ID: m.EnterpriseMemberId, EnterpriseID: m.EnterpriseId, Uid: m.Uid, Role: m.Role, Status: m.Status, JoinedUnixTime: m.JoinedUnixTime}
}
