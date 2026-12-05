// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 s0undy

package server

import (
	"log/slog"
	"net"
	"net/http"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// MetricsSocket serves the health probes and the metrics.
type MetricsSocket struct {
	status   *Status
	registry *prometheus.Registry
}

// NewMetricsSocket returns a socket reporting status and the metrics in
// registry.
func NewMetricsSocket(
	status *Status, registry *prometheus.Registry,
) *MetricsSocket {
	return &MetricsSocket{status: status, registry: registry}
}

// Handler returns the socket's HTTP handler.
func (s *MetricsSocket) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.probe(s.status.IsReady))
	mux.HandleFunc("/ready", s.probe(s.status.IsReady))
	mux.HandleFunc("/health", s.probe(s.status.IsHealthy))
	mux.HandleFunc("/healthz", s.probe(func() bool {
		return s.status.IsHealthy() && s.status.IsReady()
	}))
	mux.Handle("/metrics", promhttp.HandlerFor(s.registry,
		promhttp.HandlerOpts{Registry: s.registry}))
	return mux
}

func (s *MetricsSocket) probe(ok func() bool) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		status := http.StatusOK
		if !ok() {
			status = http.StatusServiceUnavailable
		}
		w.WriteHeader(status)
		if _, err := w.Write([]byte(http.StatusText(status))); err != nil {
			slog.Warn("could not answer a probe", "error", err)
		}
	}
}

// Serve listens on the metrics address and serves until it fails. started,
// if not nil, is closed once the socket listens.
func (s *MetricsSocket) Serve(o SocketOptions, started chan<- struct{}) error {
	l, err := net.Listen("tcp", o.MetricsAddress())
	if err != nil {
		return err
	}
	if started != nil {
		close(started)
	}
	srv := &http.Server{
		Handler:      s.Handler(),
		ReadTimeout:  o.ReadTimeoutDuration(),
		WriteTimeout: o.WriteTimeoutDuration(),
	}
	return srv.Serve(l)
}
