package models

import "time"

// AuditLog records an append-only security and business operation event.
// Before/after summaries are intentionally opaque JSON strings so callers can
// redact sensitive fields while retaining a useful change history.
type AuditLog struct {
	AuditLogId       int64  `xorm:"PK"`
	EnterpriseId     int64  `xorm:"INDEX NOT NULL"`
	BookId           int64  `xorm:"INDEX NOT NULL"`
	Uid              int64  `xorm:"INDEX NOT NULL"`
	OccurredUnixTime int64  `xorm:"INDEX NOT NULL"`
	Ip               string `xorm:"VARCHAR(64) NOT NULL"`
	Client           string `xorm:"VARCHAR(128) NOT NULL"`
	Resource         string `xorm:"VARCHAR(64) INDEX NOT NULL"`
	Action           string `xorm:"VARCHAR(32) INDEX NOT NULL"`
	BeforeSummary    string `xorm:"TEXT NOT NULL"`
	AfterSummary     string `xorm:"TEXT NOT NULL"`
	Result           string `xorm:"VARCHAR(32) INDEX NOT NULL"`
	ErrorMessage     string `xorm:"VARCHAR(255) NOT NULL"`
}

const (
	AuditResultSuccess = "success"
	AuditResultFailure = "failure"

	AuditResourceMember  = "member"
	AuditResourceRole    = "role"
	AuditResourceExpense = "expense"
	AuditResourceVoucher = "voucher"
	AuditResourcePeriod  = "period"
	AuditResourceMaster  = "master_data"
	AuditResourceExport  = "export"
)

// NewAuditLog creates a normalized event. Audit logs have no update/delete
// methods by design; correction is represented by a subsequent event.
func NewAuditLog(enterpriseID, bookID, uid int64, ip, client, resource, action, before, after, result, errMsg string) *AuditLog {
	return &AuditLog{EnterpriseId: enterpriseID, BookId: bookID, Uid: uid,
		OccurredUnixTime: time.Now().Unix(), Ip: ip, Client: client,
		Resource: resource, Action: action, BeforeSummary: before, AfterSummary: after,
		Result: result, ErrorMessage: errMsg}
}

func (a *AuditLog) IsSuccess() bool { return a != nil && a.Result == AuditResultSuccess }
