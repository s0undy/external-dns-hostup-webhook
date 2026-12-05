// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 s0undy

package main

import (
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

var envVars = []string{
	"HOSTUP_API_KEY", "DRY_RUN", "HOSTUP_DEBUG", "BATCH_SIZE",
	"DOMAIN_FILTER", "EXCLUDE_DOMAIN_FILTER", "REGEXP_DOMAIN_FILTER",
	"REGEXP_DOMAIN_FILTER_EXCLUSION", "MAX_FAIL_COUNT", "ZONE_CACHE_TTL",
	"WEBHOOK_HOST", "WEBHOOK_PORT", "METRICS_HOST", "METRICS_PORT",
	"READ_TIMEOUT", "WRITE_TIMEOUT",
}

// setEnv unsets every variable run reads, then sets the given ones on
// free localhost ports. t.Setenv first, so the original values are
// restored afterwards.
func setEnv(t *testing.T, vars map[string]string) (webhook, metrics string) {
	t.Helper()
	for _, v := range envVars {
		t.Setenv(v, "")
		if err := os.Unsetenv(v); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("WEBHOOK_HOST", "127.0.0.1")
	t.Setenv("METRICS_HOST", "127.0.0.1")
	wp, mp := freePort(t), freePort(t)
	t.Setenv("WEBHOOK_PORT", wp)
	t.Setenv("METRICS_PORT", mp)
	for k, v := range vars {
		t.Setenv(k, v)
	}
	return "http://127.0.0.1:" + wp, "http://127.0.0.1:" + mp
}

func freePort(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	return strconv.Itoa(l.Addr().(*net.TCPAddr).Port)
}

// get returns the status code of a GET, or 0 if the request failed.
func get(url string) int {
	resp, err := http.Get(url)
	if err != nil {
		return 0
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

func TestRunStopsOnBadConfiguration(t *testing.T) {
	tests := []struct {
		name string
		vars map[string]string
		want string
	}{
		{"missing API key", nil, "HOSTUP_API_KEY"},
		{
			"bad batch size",
			map[string]string{
				"HOSTUP_API_KEY": "sk_test", "BATCH_SIZE": "0",
			},
			"BATCH_SIZE",
		},
		{
			"bad port",
			map[string]string{
				"HOSTUP_API_KEY": "sk_test", "WEBHOOK_PORT": "x",
			},
			"socket options",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setEnv(t, tt.vars)
			err := run(make(chan os.Signal))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestRunProbes(t *testing.T) {
	webhook, metrics := setEnv(t,
		map[string]string{"HOSTUP_API_KEY": "sk_test"})
	sig := make(chan os.Signal, 1)
	done := make(chan error, 1)
	go func() { done <- run(sig) }()

	deadline := time.Now().Add(5 * time.Second)
	for get(metrics+"/healthz") != http.StatusOK {
		if time.Now().After(deadline) {
			t.Fatal("probes did not turn ready")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := get(webhook + "/"); got != http.StatusOK {
		t.Fatalf("webhook negotiation = %d", got)
	}

	sig <- syscall.SIGTERM
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("run did not return after the signal")
	}
	for _, path := range []string{"/health", "/ready", "/healthz"} {
		if got := get(metrics + path); got != http.StatusServiceUnavailable {
			t.Errorf("%s = %d after the signal", path, got)
		}
	}
}

func TestRunStopsWhenMetricsSocketFails(t *testing.T) {
	_, metrics := setEnv(t, map[string]string{"HOSTUP_API_KEY": "sk_test"})
	l, err := net.Listen("tcp", strings.TrimPrefix(metrics, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()

	err = run(make(chan os.Signal))
	if err == nil || !strings.Contains(err.Error(), "metrics socket") {
		t.Fatalf("err = %v", err)
	}
}
