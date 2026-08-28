package datastore

import (
	"errors"

	"xorm.io/xorm"

	"github.com/mayswind/ezbookkeeping/pkg/core"
	"github.com/mayswind/ezbookkeeping/pkg/models"
)

var ErrEnterpriseScopeRequired = errors.New("enterprise scope is required")

// ApplyEnterpriseScope appends tenant predicates to an xorm session. Callers
// should use this helper for every enterprise-owned query and never trust a
// tenant ID supplied by the client without first validating membership.
func ApplyEnterpriseScope(sess *xorm.Session, scope core.EnterpriseScope) *xorm.Session {
	if sess == nil {
		return sess
	}
	if scope.EnterpriseId <= 0 {
		// Fail closed when a tenant scope was not established.
		return sess.Where("1 = 0")
	}
	sess = sess.Where("enterprise_id = ?", scope.EnterpriseId)
	if scope.BookId > 0 {
		sess = sess.Where("book_id = ?", scope.BookId)
	}
	return sess
}

// ValidateEnterpriseScope verifies that a user is an active member of the
// selected enterprise and that the selected book belongs to that enterprise.
// It intentionally does not accept enterprise IDs from URL/body as proof.
func ValidateEnterpriseScope(sess *xorm.Session, uid int64, scope core.EnterpriseScope) (bool, error) {
	if sess == nil || uid <= 0 || scope.EnterpriseId <= 0 {
		return false, ErrEnterpriseScopeRequired
	}
	var member models.EnterpriseMember
	ok, err := sess.Where("enterprise_id = ? AND uid = ? AND deleted = ? AND status = ?", scope.EnterpriseId, uid, false, models.ENTERPRISE_MEMBER_STATUS_ACTIVE).Get(&member)
	if err != nil || !ok {
		return false, err
	}
	if scope.BookId == 0 {
		return true, nil
	}
	var book models.Book
	ok, err = sess.Where("book_id = ? AND enterprise_id = ? AND deleted = ? AND status = ?", scope.BookId, scope.EnterpriseId, false, models.BOOK_STATUS_ACTIVE).Get(&book)
	return ok, err
}
