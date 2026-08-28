package models

import "testing"

func TestAuditLogAppendShape(t *testing.T) {
	a := NewAuditLog(1, 2, 3, "127.0.0.1", "web", "expense", "approve", "{}", `{"status":"approved"}`, AuditResultSuccess, "")
	if a.EnterpriseId != 1 || a.BookId != 2 || a.Uid != 3 || a.OccurredUnixTime == 0 || !a.IsSuccess() {
		t.Fatalf("unexpected audit log: %+v", a)
	}
	if a.AuditLogId != 0 {
		t.Fatal("new audit log must not have persisted id")
	}
}
