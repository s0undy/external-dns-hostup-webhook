// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 s0undy

package server

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

var socketVars = []string{
	"WEBHOOK_HOST", "WEBHOOK_PORT", "METRICS_HOST", "METRICS_PORT",
	"READ_TIMEOUT", "WRITE_TIMEOUT", "SHUTDOWN_TIMEOUT",
}

func TestSocketOptions(t *testing.T) {
	for _, v := range socketVars {
		t.Setenv(v, "")
	}
	t.Setenv("WEBHOOK_HOST", "127.0.0.1")
	t.Setenv("WEBHOOK_PORT", "9999")
	t.Setenv("METRICS_HOST", "::")
	t.Setenv("METRICS_PORT", "9090")
	t.Setenv("READ_TIMEOUT", "1500")
	t.Setenv("WRITE_TIMEOUT", "2500")
	t.Setenv("SHUTDOWN_TIMEOUT", "3500")

	o, err := NewSocketOptions()
	if err != nil {
		t.Fatal(err)
	}
	if got := o.WebhookAddress(); got != "127.0.0.1:9999" {
		t.Errorf("webhook address = %q", got)
	}
	if got := o.MetricsAddress(); got != "[::]:9090" {
		t.Errorf("metrics address = %q", got)
	}
	if o.ReadTimeoutDuration() != 1500*time.Millisecond ||
		o.WriteTimeoutDuration() != 2500*time.Millisecond ||
		o.ShutdownTimeoutDuration() != 3500*time.Millisecond {
		t.Errorf("timeouts = %v, %v, %v", o.ReadTimeoutDuration(),
			o.WriteTimeoutDuration(), o.ShutdownTimeoutDuration())
	}
}

func TestProbes(t *testing.T) {
	tests := []struct {
		healthy, ready bool
		want           map[string]int
	}{
		{true, true, map[string]int{
			"/": 200, "/ready": 200, "/health": 200, "/healthz": 200,
		}},
		{true, false, map[string]int{
			"/": 503, "/ready": 503, "/health": 200, "/healthz": 503,
		}},
		{false, true, map[string]int{
			"/": 200, "/ready": 200, "/health": 503, "/healthz": 503,
		}},
	}
	for _, tt := range tests {
		status := &Status{}
		status.SetHealthy(tt.healthy)
		status.SetReady(tt.ready)
		srv := httptest.NewServer(
			NewMetricsSocket(status, prometheus.NewRegistry()).Handler())
		for path, want := range tt.want {
			resp, err := http.Get(srv.URL + path)
			if err != nil {
				t.Fatal(err)
			}
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode != want ||
				string(body) != http.StatusText(want) {
				t.Errorf("healthy=%v ready=%v %s = %d %q, want %d",
					tt.healthy, tt.ready, path, resp.StatusCode, body,
					want)
			}
		}
		srv.Close()
	}
}

func TestMetricsEndpoint(t *testing.T) {
	reg := prometheus.NewRegistry()
	c := prometheus.NewCounter(prometheus.CounterOpts{
		Name: "test_counter_total", Help: "test",
	})
	reg.MustRegister(c)
	c.Inc()
	srv := httptest.NewServer(NewMetricsSocket(&Status{}, reg).Handler())
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(body), "test_counter_total 1") {
		t.Fatalf("metrics = %s", body)
	}
}

func TestServe(t *testing.T) {
	// Find a free port, then let Serve listen on it.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := uint16(l.Addr().(*net.TCPAddr).Port)
	_ = l.Close()

	status := &Status{}
	status.SetHealthy(true)
	o := SocketOptions{MetricsHost: "127.0.0.1", MetricsPort: port}
	sock := NewMetricsSocket(status, prometheus.NewRegistry())
	started := make(chan struct{})
	go func() { _ = sock.Serve(o, started) }()
	<-started

	resp, err := http.Get("http://" + o.MetricsAddress() + "/health")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	// The address is now in use.
	if err := sock.Serve(o, nil); err == nil {
		t.Fatal("expected an error for an address in use")
	}
}
