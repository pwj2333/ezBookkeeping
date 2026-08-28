package models

// EnterpriseRole represents a role available in an enterprise. Built-in roles
// use EnterpriseId == 0 and can be copied/customized for a specific enterprise.
type EnterpriseRole struct {
	EnterpriseRoleId int64  `xorm:"PK"`
	EnterpriseId     int64  `xorm:"INDEX NOT NULL"`
	Code             string `xorm:"UNIQUE(UQE_enterprise_role_enterprise_code_deleted) VARCHAR(64) NOT NULL"`
	Name             string `xorm:"VARCHAR(128) NOT NULL"`
	Builtin          bool   `xorm:"NOT NULL"`
	Deleted          bool   `xorm:"UNIQUE(UQE_enterprise_role_enterprise_code_deleted) INDEX NOT NULL"`
	CreatedUnixTime  int64
	UpdatedUnixTime  int64
	DeletedUnixTime  int64
}

// EnterpriseRolePermission links a role code to a resource action and its
// data scope. Permission strings use the resource:action format.
type EnterpriseRolePermission struct {
	EnterpriseRolePermissionId int64               `xorm:"PK"`
	RoleId                     int64               `xorm:"UNIQUE(UQE_enterprise_role_permission_role_permission) INDEX NOT NULL"`
	Permission                 string              `xorm:"UNIQUE(UQE_enterprise_role_permission_role_permission) VARCHAR(128) NOT NULL"`
	Scope                      EnterpriseDataScope `xorm:"TINYINT NOT NULL"`
	CreatedUnixTime            int64
}

// EnterpriseDataScope limits which records a member may access.
type EnterpriseDataScope byte

const (
	ENTERPRISE_DATA_SCOPE_NONE       EnterpriseDataScope = 0
	ENTERPRISE_DATA_SCOPE_OWN        EnterpriseDataScope = 1
	ENTERPRISE_DATA_SCOPE_DEPARTMENT EnterpriseDataScope = 2
	ENTERPRISE_DATA_SCOPE_BOOK       EnterpriseDataScope = 3
	ENTERPRISE_DATA_SCOPE_ENTERPRISE EnterpriseDataScope = 4
)

// Built-in enterprise role codes.
const (
	ENTERPRISE_ROLE_OWNER              = "owner"
	ENTERPRISE_ROLE_ADMIN              = "admin"
	ENTERPRISE_ROLE_FINANCE_MANAGER    = "finance_manager"
	ENTERPRISE_ROLE_ACCOUNTANT         = "accountant"
	ENTERPRISE_ROLE_CASHIER            = "cashier"
	ENTERPRISE_ROLE_APPROVER           = "approver"
	ENTERPRISE_ROLE_DEPARTMENT_MANAGER = "department_manager"
	ENTERPRISE_ROLE_EMPLOYEE           = "employee"
	ENTERPRISE_ROLE_VIEWER             = "viewer"
)
