// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 s0undy

package api

import (
	"errors"
	"fmt"
	"sync"
	"time"
)

const (
	// DefaultBudgetLimit and DefaultBudgetWindow are HostUp's per-key
	// request limit. A lower limit leaves room for other users of the key.
	DefaultBudgetLimit  = 300
	DefaultBudgetWindow = 5 * time.Minute
)

// ErrBudgetExhausted is returned, wrapped in a *BudgetError, when a
// request would go over the request budget.
var ErrBudgetExhausted = errors.New("HostUp API request budget used up")

// BudgetError tells when the budget allows the next request.
type BudgetError struct {
	RetryAt time.Time
}

func (e *BudgetError) Error() string {
	return fmt.Sprintf("%s until %s", ErrBudgetExhausted,
		e.RetryAt.UTC().Format(time.RFC3339))
}

func (e *BudgetError) Unwrap() error {
	return ErrBudgetExhausted
}

// Budget limits requests to limit per window. HostUp answers an over-budget
// request with a 500 that looks like any other server error, so requests
// are refused locally first. A sliding window is used: it never allows more
// than limit requests in any window, whenever HostUp's own window starts.
type Budget struct {
	mu     sync.Mutex
	limit  int
	window time.Duration
	now    func() time.Time
	calls  []time.Time
	// Set by Exhaust: no request is allowed before it.
	blockedUntil time.Time
}

// NewBudget returns a budget of limit requests per window.
func NewBudget(limit int, window time.Duration) *Budget {
	return &Budget{
		limit:  limit,
		window: window,
		now:    time.Now,
		calls:  make([]time.Time, 0, limit),
	}
}

// Take counts one request, or returns a *BudgetError if none is left.
func (b *Budget) Take() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	b.expire(now)
	if now.Before(b.blockedUntil) {
		return &BudgetError{RetryAt: b.blockedUntil}
	}
	if len(b.calls) >= b.limit {
		return &BudgetError{RetryAt: b.calls[0].Add(b.window)}
	}
	b.calls = append(b.calls, now)
	return nil
}

// Remaining returns the number of requests left in the current window.
func (b *Budget) Remaining() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	b.expire(now)
	if now.Before(b.blockedUntil) {
		return 0
	}
	return b.limit - len(b.calls)
}

// ResetAt returns when the oldest counted request leaves the window, or
// the zero time if no request is counted. After Exhaust, it returns the
// end of the pause until the pause is over.
func (b *Budget) ResetAt() time.Time {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	b.expire(now)
	if now.Before(b.blockedUntil) {
		return b.blockedUntil
	}
	if len(b.calls) == 0 {
		return time.Time{}
	}
	return b.calls[0].Add(b.window)
}

// Exhaust refuses every request for one window from now. HostUp's window
// cannot be read, so a whole window is the shortest pause known to be
// long enough. It returns when requests are allowed again.
func (b *Budget) Exhaust() time.Time {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.blockedUntil = b.now().Add(b.window)
	return b.blockedUntil
}

// Limit returns the number of requests allowed per window.
func (b *Budget) Limit() int {
	return b.limit
}

func (b *Budget) expire(now time.Time) {
	i := 0
	for i < len(b.calls) && !now.Before(b.calls[i].Add(b.window)) {
		i++
	}
	if i > 0 {
		b.calls = append(b.calls[:0], b.calls[i:]...)
	}
}
