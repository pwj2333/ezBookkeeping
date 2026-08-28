package models

import (
	"testing"
	"time"
)

func TestFinancialPeriodLifecycleAndBoundaries(t *testing.T) {
	p, err := NewFinancialPeriod(1, 2, 2026, 2)
	if err != nil {
		t.Fatal(err)
	}
	if got := time.Unix(p.StartUnixTime, 0).UTC().Month(); got != time.February {
		t.Fatalf("month = %v", got)
	}
	if err := ValidatePostingDate(p, 1, 2, p.StartUnixTime); err != nil {
		t.Fatal(err)
	}
	if err := ValidatePostingDate(p, 1, 2, p.EndUnixTime); err == nil {
		t.Fatal("end boundary should be outside period")
	}
	if err := p.Close(9); err != nil {
		t.Fatal(err)
	}
	if err := p.EnsureDateAllowed(p.StartUnixTime); err != ErrFinancialPeriodClosed {
		t.Fatalf("closed date error = %v", err)
	}
	if err := p.Reopen(9, false); err != ErrFinancialPeriodPermission {
		t.Fatalf("permission error = %v", err)
	}
	if err := p.Reopen(9, true); err != nil {
		t.Fatal(err)
	}
}

func TestNewFinancialPeriodValidation(t *testing.T) {
	if _, err := NewFinancialPeriod(1, 1, 2026, 13); err != ErrFinancialPeriodInvalid {
		t.Fatalf("error = %v", err)
	}
}
