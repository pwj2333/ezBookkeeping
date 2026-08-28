package models

// EnterpriseStatus represents the lifecycle state of an enterprise.
type EnterpriseStatus byte

const (
	ENTERPRISE_STATUS_DISABLED EnterpriseStatus = 0
	ENTERPRISE_STATUS_ACTIVE   EnterpriseStatus = 1
)

// Enterprise represents an organization that owns one or more accounting books.
type Enterprise struct {
	EnterpriseId    int64            `xorm:"PK"`
	Name            string           `xorm:"VARCHAR(128) NOT NULL"`
	Code            string           `xorm:"VARCHAR(32) UNIQUE(UQE_enterprise_code_deleted) NOT NULL"`
	TaxNumber       string           `xorm:"VARCHAR(32)"`
	OwnerUid        int64            `xorm:"INDEX NOT NULL"`
	Status          EnterpriseStatus `xorm:"TINYINT NOT NULL"`
	Deleted         bool             `xorm:"UNIQUE(UQE_enterprise_code_deleted) INDEX NOT NULL"`
	CreatedUnixTime int64
	UpdatedUnixTime int64
	DeletedUnixTime int64
}

// BookStatus represents the lifecycle state of an accounting book.
type BookStatus byte

const (
	BOOK_STATUS_DISABLED BookStatus = 0
	BOOK_STATUS_ACTIVE   BookStatus = 1
)

// Book represents an accounting book belonging to an enterprise.
type Book struct {
	BookId               int64      `xorm:"PK"`
	EnterpriseId         int64      `xorm:"UNIQUE(UQE_book_enterprise_name_deleted) INDEX NOT NULL"`
	Name                 string     `xorm:"UNIQUE(UQE_book_enterprise_name_deleted) VARCHAR(128) NOT NULL"`
	Currency             string     `xorm:"VARCHAR(3) NOT NULL"`
	FiscalYearStartMonth int8       `xorm:"TINYINT NOT NULL"`
	AccountingStandard   string     `xorm:"VARCHAR(64) NOT NULL"`
	Status               BookStatus `xorm:"TINYINT NOT NULL"`
	Deleted              bool       `xorm:"UNIQUE(UQE_book_enterprise_name_deleted) INDEX NOT NULL"`
	CreatedUnixTime      int64
	UpdatedUnixTime      int64
	DeletedUnixTime      int64
}

// EnterpriseMemberStatus represents the membership state in an enterprise.
type EnterpriseMemberStatus byte

const (
	ENTERPRISE_MEMBER_STATUS_DISABLED EnterpriseMemberStatus = 0
	ENTERPRISE_MEMBER_STATUS_ACTIVE   EnterpriseMemberStatus = 1
)

// EnterpriseMember links a user to an enterprise. Memberships are soft-deleted.
type EnterpriseMember struct {
	EnterpriseMemberId int64                  `xorm:"PK"`
	EnterpriseId       int64                  `xorm:"UNIQUE(UQE_enterprise_member_enterprise_uid_deleted) INDEX NOT NULL"`
	Uid                int64                  `xorm:"UNIQUE(UQE_enterprise_member_enterprise_uid_deleted) INDEX NOT NULL"`
	Role               string                 `xorm:"VARCHAR(32) NOT NULL"`
	Status             EnterpriseMemberStatus `xorm:"TINYINT NOT NULL"`
	Deleted            bool                   `xorm:"UNIQUE(UQE_enterprise_member_enterprise_uid_deleted) INDEX NOT NULL"`
	JoinedUnixTime     int64                  `xorm:"NOT NULL"`
	CreatedUnixTime    int64
	UpdatedUnixTime    int64
	DeletedUnixTime    int64
}
