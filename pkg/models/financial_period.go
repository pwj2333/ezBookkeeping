package models

import (
	"errors"
	"time"
)

var (
	ErrFinancialPeriodInvalid    = errors.New("invalid financial period")
	ErrFinancialPeriodClosed     = errors.New("financial period is closed")
	ErrFinancialPeriodPermission = errors.New("financial period permission denied")
)

// FinancialPeriodStatus tracks whether a monthly book period accepts writes.
type FinancialPeriodStatus byte

const (
	FINANCIAL_PERIOD_STATUS_OPEN   FinancialPeriodStatus = 1
	FINANCIAL_PERIOD_STATUS_CLOSED FinancialPeriodStatus = 2
)

// FinancialPeriod is a book-scoped calendar month. Boundaries are UTC unix
// seconds and use an inclusive start/exclusive end interval.
type FinancialPeriod struct {
	FinancialPeriodId int64                 `xorm:"PK"`
	EnterpriseId      int64                 `xorm:"UNIQUE(UQE_financial_period_book_year_month_deleted) INDEX NOT NULL"`
	BookId            int64                 `xorm:"UNIQUE(UQE_financial_period_book_year_month_deleted) INDEX NOT NULL"`
	Year              int                   `xorm:"UNIQUE(UQE_financial_period_book_year_month_deleted) INDEX NOT NULL"`
	Month             int                   `xorm:"UNIQUE(UQE_financial_period_book_year_month_deleted) INDEX NOT NULL"`
	StartUnixTime     int64                 `xorm:"INDEX NOT NULL"`
	EndUnixTime       int64                 `xorm:"INDEX NOT NULL"`
	Status            FinancialPeriodStatus `xorm:"INDEX NOT NULL"`
	ClosedByUid       int64                 `xorm:"INDEX NOT NULL"`
	ClosedUnixTime    int64                 `xorm:"INDEX NOT NULL"`
	Version           int64                 `xorm:"NOT NULL"`
	Deleted           bool                  `xorm:"UNIQUE(UQE_financial_period_book_year_month_deleted) INDEX NOT NULL"`
	CreatedUnixTime   int64
	UpdatedUnixTime   int64
	DeletedUnixTime   int64
}

// NewFinancialPeriod creates an open UTC calendar month.
func NewFinancialPeriod(enterpriseID, bookID int64, year, month int) (*FinancialPeriod, error) {
	if enterpriseID <= 0 || bookID <= 0 || year < 1 || month < 1 || month > 12 {
		return nil, ErrFinancialPeriodInvalid
	}
	start := time.Date(year, time.Month(month), 1, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 1, 0)
	now := time.Now().Unix()
	return &FinancialPeriod{EnterpriseId: enterpriseID, BookId: bookID, Year: year, Month: month,
		StartUnixTime: start.Unix(), EndUnixTime: end.Unix(), Status: FINANCIAL_PERIOD_STATUS_OPEN,
		Version: 1, CreatedUnixTime: now, UpdatedUnixTime: now}, nil
}

func (p *FinancialPeriod) IsOpen() bool {
	return p != nil && !p.Deleted && p.Status == FINANCIAL_PERIOD_STATUS_OPEN
}

func (p *FinancialPeriod) Contains(unixTime int64) bool {
	return p != nil && unixTime >= p.StartUnixTime && unixTime < p.EndUnixTime
}

func (p *FinancialPeriod) EnsureDateAllowed(unixTime int64) error {
	if !p.Contains(unixTime) {
		return ErrFinancialPeriodInvalid
	}
	if !p.IsOpen() {
		return ErrFinancialPeriodClosed
	}
	return nil
}

func (p *FinancialPeriod) Close(actorUid int64) error {
	if p == nil || p.Deleted || p.Status != FINANCIAL_PERIOD_STATUS_OPEN || actorUid <= 0 {
		return ErrFinancialPeriodInvalid
	}
	p.Status = FINANCIAL_PERIOD_STATUS_CLOSED
	p.ClosedByUid, p.ClosedUnixTime = actorUid, time.Now().Unix()
	p.UpdatedUnixTime, p.Version = p.ClosedUnixTime, p.Version+1
	return nil
}

// Reopen requires an explicit financial-manager authorization from the caller.
func (p *FinancialPeriod) Reopen(actorUid int64, authorized bool) error {
	if p == nil || p.Deleted || p.Status != FINANCIAL_PERIOD_STATUS_CLOSED || actorUid <= 0 {
		return ErrFinancialPeriodInvalid
	}
	if !authorized {
		return ErrFinancialPeriodPermission
	}
	p.Status = FINANCIAL_PERIOD_STATUS_OPEN
	p.ClosedByUid, p.ClosedUnixTime = 0, 0
	p.UpdatedUnixTime, p.Version = time.Now().Unix(), p.Version+1
	return nil
}

// ValidatePostingDate enforces both book scope and open-period status.
func ValidatePostingDate(period *FinancialPeriod, enterpriseID, bookID int64, unixTime int64) error {
	if period == nil || period.EnterpriseId != enterpriseID || period.BookId != bookID {
		return ErrFinancialPeriodInvalid
	}
	return period.EnsureDateAllowed(unixTime)
}
