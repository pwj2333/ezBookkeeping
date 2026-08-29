package models

// SubjectDirection describes the normal balance direction of an accounting subject.
type SubjectDirection byte

const (
	SUBJECT_DIRECTION_DEBIT  SubjectDirection = 1
	SUBJECT_DIRECTION_CREDIT SubjectDirection = 2
	SUBJECT_DIRECTION_BOTH   SubjectDirection = 3
)

// AccountingSubjectStatus is the lifecycle state of a subject.
type AccountingSubjectStatus byte

const (
	ACCOUNTING_SUBJECT_STATUS_DISABLED AccountingSubjectStatus = 0
	ACCOUNTING_SUBJECT_STATUS_ACTIVE   AccountingSubjectStatus = 1
)

// SubjectClass identifies whether a subject participates in the income statement.
type SubjectClass string

const (
	SUBJECT_CLASS_OTHER   SubjectClass = "other"
	SUBJECT_CLASS_ASSET   SubjectClass = "asset"
	SUBJECT_CLASS_LIAB    SubjectClass = "liability"
	SUBJECT_CLASS_EQUITY  SubjectClass = "equity"
	SUBJECT_CLASS_COST    SubjectClass = "cost"
	SUBJECT_CLASS_INCOME  SubjectClass = "income"
	SUBJECT_CLASS_EXPENSE SubjectClass = "expense"
)

// AccountingSubject is a chart-of-accounts node scoped to an accounting book.
// A subject can be posted only when it is a leaf and AllowPosting is true.
type AccountingSubject struct {
	SubjectId       int64                   `xorm:"PK"`
	BookId          int64                   `xorm:"UNIQUE(UQE_subject_book_code_deleted) INDEX NOT NULL"`
	Code            string                  `xorm:"UNIQUE(UQE_subject_book_code_deleted) VARCHAR(32) NOT NULL"`
	Name            string                  `xorm:"VARCHAR(128) NOT NULL"`
	ParentSubjectId int64                   `xorm:"INDEX NOT NULL"`
	Direction       SubjectDirection        `xorm:"TINYINT NOT NULL"`
	Class           SubjectClass            `xorm:"VARCHAR(16) NOT NULL DEFAULT 'other'"`
	IsLeaf          bool                    `xorm:"NOT NULL"`
	AllowPosting    bool                    `xorm:"NOT NULL"`
	Status          AccountingSubjectStatus `xorm:"TINYINT NOT NULL"`
	Builtin         bool                    `xorm:"NOT NULL"`
	Used            bool                    `xorm:"NOT NULL"`
	Deleted         bool                    `xorm:"UNIQUE(UQE_subject_book_code_deleted) INDEX NOT NULL"`
	CreatedUnixTime int64
	UpdatedUnixTime int64
	DeletedUnixTime int64
}

// CanPost reports whether a subject is eligible for a journal entry line.
func (s *AccountingSubject) CanPost() bool {
	return s != nil && s.IsLeaf && s.AllowPosting && s.Status == ACCOUNTING_SUBJECT_STATUS_ACTIVE && !s.Deleted
}

// CanDelete reports whether the subject may be soft-deleted. Used subjects
// must remain in the chart for historical voucher references.
func (s *AccountingSubject) CanDelete() bool {
	return s != nil && !s.Used && !s.Deleted
}
