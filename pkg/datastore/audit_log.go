package datastore

import (
	"encoding/csv"
	"io"
	"strconv"
	"time"

	"github.com/mayswind/ezbookkeeping/pkg/core"
	"github.com/mayswind/ezbookkeeping/pkg/models"
)

// InsertAuditLog appends an audit event. Existing rows are never updated.
func (s *DataStore) InsertAuditLog(c core.Context, log *models.AuditLog) error {
	if log == nil {
		return nil
	}
	if log.OccurredUnixTime == 0 {
		log.OccurredUnixTime = time.Now().Unix()
	}
	_, err := s.Choose(log.EnterpriseId).NewSession(c).Insert(log)
	return err
}

// ListAuditLogs returns events constrained to the request enterprise/book.
func (s *DataStore) ListAuditLogs(c core.Context, scope core.EnterpriseScope, limit int) ([]*models.AuditLog, error) {
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	sess := s.Choose(scope.EnterpriseId).NewSession(c).Where("enterprise_id = ?", scope.EnterpriseId)
	if scope.BookId > 0 {
		sess = sess.And("book_id = ?", scope.BookId)
	}
	logs := make([]*models.AuditLog, 0, limit)
	err := sess.OrderBy("occurred_unix_time DESC").Limit(limit).Find(&logs)
	return logs, err
}

// ExportAuditLogsCSV writes a stable CSV representation for compliance export.
func ExportAuditLogsCSV(w io.Writer, logs []*models.AuditLog) error {
	cw := csv.NewWriter(w)
	if err := cw.Write([]string{"id", "enterprise_id", "book_id", "uid", "occurred_unix_time", "ip", "client", "resource", "action", "before", "after", "result", "error"}); err != nil {
		return err
	}
	for _, a := range logs {
		if a == nil {
			continue
		}
		if err := cw.Write([]string{fmtInt(a.AuditLogId), fmtInt(a.EnterpriseId), fmtInt(a.BookId), fmtInt(a.Uid), fmtInt(a.OccurredUnixTime), a.Ip, a.Client, a.Resource, a.Action, a.BeforeSummary, a.AfterSummary, a.Result, a.ErrorMessage}); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

func fmtInt(v int64) string { return strconv.FormatInt(v, 10) }
