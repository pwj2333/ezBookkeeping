package api

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mayswind/ezbookkeeping/pkg/core"
	"github.com/mayswind/ezbookkeeping/pkg/datastore"
	"github.com/mayswind/ezbookkeeping/pkg/models"
	"github.com/mayswind/ezbookkeeping/pkg/settings"
)

func TestEnterpriseContextListsOnlyActiveMembershipsAndBooks(t *testing.T) {
	store := setupEnterpriseContextStore(t)
	ctx := newReportContext("", 7)

	response, apiErr := EnterpriseContexts.ContextHandler(ctx)
	require.Nil(t, apiErr)
	context := response.(*EnterpriseContextResponse)
	require.Len(t, context.Enterprises, 1)

	enterprise := context.Enterprises[0]
	assert.Equal(t, int64(1), enterprise.ID)
	assert.Equal(t, "Cloud", enterprise.Name)
	require.Len(t, enterprise.Books, 1)
	assert.Equal(t, int64(10), enterprise.Books[0].ID)
	assert.Equal(t, "Main", enterprise.Books[0].Name)
	assert.Equal(t, []string{"enterprise:read", "expense:approve", "expense:create"}, enterprise.Permissions)

	var inactiveEnterprise models.Enterprise
	found, err := store.Choose(2).NewSession(core.NewNullContext()).ID(2).Get(&inactiveEnterprise)
	require.NoError(t, err)
	assert.True(t, found)
}

func TestEnterpriseContextReturnsNoEnterpriseForUserWithoutMembership(t *testing.T) {
	setupEnterpriseContextStore(t)
	ctx := newReportContext("", 99)

	response, apiErr := EnterpriseContexts.ContextHandler(ctx)
	require.Nil(t, apiErr)
	assert.Empty(t, response.(*EnterpriseContextResponse).Enterprises)
}

func setupEnterpriseContextStore(t *testing.T) *datastore.DataStore {
	t.Helper()
	path := t.TempDir() + string(os.PathSeparator) + "enterprise-context.db"
	config := &settings.Config{DatabaseConfig: &settings.DatabaseConfig{DatabaseType: settings.Sqlite3DbType, DatabasePath: path, MaxIdleConnection: 1, MaxOpenConnection: 1}}
	if err := datastore.InitializeDataStore(config); err != nil {
		if strings.Contains(err.Error(), "requires cgo") {
			t.Skip("sqlite integration tests require CGO_ENABLED=1")
		}
		require.NoError(t, err)
	}
	store := datastore.Container.UserStore
	if err := store.SyncStructs(new(models.Enterprise), new(models.Book), new(models.EnterpriseMember), new(models.EnterpriseRole), new(models.EnterpriseRolePermission)); err != nil {
		if strings.Contains(err.Error(), "requires cgo") {
			t.Skip("sqlite integration tests require CGO_ENABLED=1")
		}
		require.NoError(t, err)
	}

	now := time.Now().Unix()
	_, err := store.Choose(1).NewSession(core.NewNullContext()).Insert(
		&models.Enterprise{EnterpriseId: 1, Name: "Cloud", Code: "cloud", OwnerUid: 7, Status: models.ENTERPRISE_STATUS_ACTIVE},
		&models.Enterprise{EnterpriseId: 2, Name: "Hidden", Code: "hidden", OwnerUid: 7, Status: models.ENTERPRISE_STATUS_ACTIVE},
		&models.Book{BookId: 10, EnterpriseId: 1, Name: "Main", Currency: "CNY", FiscalYearStartMonth: 1, AccountingStandard: "CAS", Status: models.BOOK_STATUS_ACTIVE},
		&models.Book{BookId: 11, EnterpriseId: 1, Name: "Disabled", Currency: "CNY", FiscalYearStartMonth: 1, AccountingStandard: "CAS", Status: models.BOOK_STATUS_DISABLED},
		&models.EnterpriseMember{EnterpriseMemberId: 1, EnterpriseId: 1, Uid: 7, Role: models.ENTERPRISE_ROLE_OWNER, Status: models.ENTERPRISE_MEMBER_STATUS_ACTIVE, JoinedUnixTime: now},
		&models.EnterpriseMember{EnterpriseMemberId: 2, EnterpriseId: 2, Uid: 7, Role: models.ENTERPRISE_ROLE_VIEWER, Status: models.ENTERPRISE_MEMBER_STATUS_DISABLED, JoinedUnixTime: now},
		&models.EnterpriseRole{EnterpriseRoleId: 1, EnterpriseId: 0, Code: models.ENTERPRISE_ROLE_OWNER, Name: "Owner", Builtin: true},
		&models.EnterpriseRolePermission{EnterpriseRolePermissionId: 1, RoleId: 1, Permission: "expense:create", Scope: models.ENTERPRISE_DATA_SCOPE_BOOK},
		&models.EnterpriseRolePermission{EnterpriseRolePermissionId: 2, RoleId: 1, Permission: "enterprise:read", Scope: models.ENTERPRISE_DATA_SCOPE_ENTERPRISE},
		&models.EnterpriseRolePermission{EnterpriseRolePermissionId: 3, RoleId: 1, Permission: "expense:approve", Scope: models.ENTERPRISE_DATA_SCOPE_BOOK},
	)
	require.NoError(t, err)
	return store
}
