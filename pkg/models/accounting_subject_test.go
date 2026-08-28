package models

import "testing"

func TestAccountingSubjectPostingRules(t *testing.T) {
	subject := &AccountingSubject{IsLeaf: true, AllowPosting: true, Status: ACCOUNTING_SUBJECT_STATUS_ACTIVE}
	if !subject.CanPost() {
		t.Fatal("active leaf subject should allow posting")
	}
	subject.IsLeaf = false
	if subject.CanPost() {
		t.Fatal("parent subject must not allow posting")
	}
	subject.IsLeaf = true
	subject.Used = true
	if subject.CanDelete() {
		t.Fatal("used subject must not be deleted")
	}
}

func TestAccountingAuxiliaryActiveRule(t *testing.T) {
	auxiliary := &AccountingAuxiliary{Status: ACCOUNTING_SUBJECT_STATUS_ACTIVE}
	if !auxiliary.IsActive() {
		t.Fatal("active auxiliary should be selectable")
	}
	auxiliary.Deleted = true
	if auxiliary.IsActive() {
		t.Fatal("deleted auxiliary must not be selectable")
	}
}
