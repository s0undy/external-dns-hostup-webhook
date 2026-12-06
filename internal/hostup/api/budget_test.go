// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 s0undy

package api

import (
	"errors"
	"testing"
	"time"
)

func TestBudget(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	b := NewBudget(2, time.Minute)
	b.now = func() time.Time { return now }

	for i := range 2 {
		if err := b.Take(); err != nil {
			t.Fatalf("take %d: %v", i, err)
		}
		now = now.Add(10 * time.Second)
	}
	if got := b.Remaining(); got != 0 {
		t.Fatalf("remaining = %d, want 0", got)
	}

	err := b.Take()
	var be *BudgetError
	if !errors.As(err, &be) || !errors.Is(err, ErrBudgetExhausted) {
		t.Fatalf("err = %v, want *BudgetError", err)
	}
	want := time.Date(2026, 12, 5, 12, 1, 0, 0, time.UTC)
	if !be.RetryAt.Equal(want) {
		t.Fatalf("RetryAt = %v, want %v", be.RetryAt, want)
	}

	// The first call leaves the window one minute after it was made.
	now = want
	if got := b.Remaining(); got != 1 {
		t.Fatalf("remaining = %d, want 1", got)
	}
	if err := b.Take(); err != nil {
		t.Fatalf("take after expiry: %v", err)
	}
	if b.Limit() != 2 {
		t.Fatalf("limit = %d, want 2", b.Limit())
	}
}

func TestBudgetExhaust(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	b := NewBudget(10, time.Minute)
	b.now = func() time.Time { return now }
	if err := b.Take(); err != nil {
		t.Fatal(err)
	}

	now = now.Add(30 * time.Second)
	until := b.Exhaust()
	want := now.Add(time.Minute)
	if !until.Equal(want) {
		t.Fatalf("Exhaust = %v, want %v", until, want)
	}
	err := b.Take()
	var be *BudgetError
	if !errors.As(err, &be) || !be.RetryAt.Equal(want) {
		t.Fatalf("err = %v, want RetryAt %v", err, want)
	}
	if got := b.Remaining(); got != 0 {
		t.Fatalf("remaining = %d, want 0", got)
	}
	if got := b.ResetAt(); !got.Equal(want) {
		t.Fatalf("ResetAt = %v, want %v", got, want)
	}

	// The refused take was not counted; the first call has expired.
	now = want
	if got := b.Remaining(); got != 10 {
		t.Fatalf("remaining = %d, want 10", got)
	}
	if err := b.Take(); err != nil {
		t.Fatalf("take after the pause: %v", err)
	}
}
