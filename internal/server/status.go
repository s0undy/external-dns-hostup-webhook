// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 s0undy

package server

import "sync/atomic"

// Status holds the liveness and readiness flags.
type Status struct {
	healthy atomic.Bool
	ready   atomic.Bool
}

// SetHealthy sets the liveness flag.
func (s *Status) SetHealthy(v bool) { s.healthy.Store(v) }

// SetReady sets the readiness flag.
func (s *Status) SetReady(v bool) { s.ready.Store(v) }

// IsHealthy returns the liveness flag.
func (s *Status) IsHealthy() bool { return s.healthy.Load() }

// IsReady returns the readiness flag.
func (s *Status) IsReady() bool { return s.ready.Load() }
