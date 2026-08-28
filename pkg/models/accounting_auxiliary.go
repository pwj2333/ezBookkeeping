package models

// AuxiliaryDimension identifies the auxiliary accounting dimension.
type AuxiliaryDimension byte

const (
	AUXILIARY_DIMENSION_DEPARTMENT   AuxiliaryDimension = 1
	AUXILIARY_DIMENSION_PROJECT      AuxiliaryDimension = 2
	AUXILIARY_DIMENSION_CUSTOMER     AuxiliaryDimension = 3
	AUXILIARY_DIMENSION_SUPPLIER     AuxiliaryDimension = 4
	AUXILIARY_DIMENSION_CASH_ACCOUNT AuxiliaryDimension = 5
)

// AccountingAuxiliary stores a code/name pair for a book-level auxiliary
// dimension. ParentId allows departments and projects to form hierarchies.
type AccountingAuxiliary struct {
	AuxiliaryId     int64                   `xorm:"PK"`
	BookId          int64                   `xorm:"UNIQUE(UQE_auxiliary_book_type_code_deleted) INDEX NOT NULL"`
	Dimension       AuxiliaryDimension      `xorm:"UNIQUE(UQE_auxiliary_book_type_code_deleted) INDEX NOT NULL"`
	Code            string                  `xorm:"UNIQUE(UQE_auxiliary_book_type_code_deleted) VARCHAR(64) NOT NULL"`
	Name            string                  `xorm:"VARCHAR(128) NOT NULL"`
	ParentId        int64                   `xorm:"INDEX NOT NULL"`
	Status          AccountingSubjectStatus `xorm:"TINYINT NOT NULL"`
	Deleted         bool                    `xorm:"UNIQUE(UQE_auxiliary_book_type_code_deleted) INDEX NOT NULL"`
	CreatedUnixTime int64
	UpdatedUnixTime int64
	DeletedUnixTime int64
}

// IsActive reports whether this dimension value can be selected on a voucher.
func (a *AccountingAuxiliary) IsActive() bool {
	return a != nil && a.Status == ACCOUNTING_SUBJECT_STATUS_ACTIVE && !a.Deleted
}
