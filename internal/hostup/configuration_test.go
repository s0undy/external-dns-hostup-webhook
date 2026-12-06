// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 s0undy

package hostup

import (
	"os"
	"slices"
	"strings"
	"testing"
)

var configVars = []string{
	"HOSTUP_API_KEY", "DRY_RUN", "HOSTUP_DEBUG", "BATCH_SIZE",
	"DOMAIN_FILTER", "EXCLUDE_DOMAIN_FILTER", "REGEXP_DOMAIN_FILTER",
	"REGEXP_DOMAIN_FILTER_EXCLUSION", "MAX_FAIL_COUNT", "ZONE_CACHE_TTL",
	"REQUEST_BUDGET",
}

// clearEnv unsets every configuration variable for the test. t.Setenv
// first, so the original values are restored afterwards.
func clearEnv(t *testing.T) {
	t.Helper()
	for _, v := range configVars {
		t.Setenv(v, "")
		if err := os.Unsetenv(v); err != nil {
			t.Fatal(err)
		}
	}
}

func TestNewConfigurationDefaults(t *testing.T) {
	clearEnv(t)
	t.Setenv("HOSTUP_API_KEY", "sk_test")

	cfg, err := NewConfiguration()
	if err != nil {
		t.Fatal(err)
	}
	want := Configuration{
		APIKey: "sk_test", BatchSize: 1000, MaxFailCount: -1,
	}
	if cfg.APIKey != want.APIKey || cfg.BatchSize != want.BatchSize ||
		cfg.MaxFailCount != want.MaxFailCount || cfg.DryRun ||
		cfg.Debug || cfg.ZoneCacheTTL != 0 || cfg.RequestBudget != 300 ||
		len(cfg.DomainFilter) != 0 || len(cfg.ExcludeDomains) != 0 ||
		cfg.RegexDomainFilter != "" || cfg.RegexDomainExclusion != "" {
		t.Fatalf("cfg = %+v", *cfg)
	}
}

func TestNewConfigurationValues(t *testing.T) {
	clearEnv(t)
	t.Setenv("HOSTUP_API_KEY", "sk_test")
	t.Setenv("DRY_RUN", "true")
	t.Setenv("HOSTUP_DEBUG", "true")
	t.Setenv("BATCH_SIZE", "50")
	t.Setenv("DOMAIN_FILTER", "a.se, b.se")
	t.Setenv("EXCLUDE_DOMAIN_FILTER", "x.a.se")
	t.Setenv("MAX_FAIL_COUNT", "3")
	t.Setenv("ZONE_CACHE_TTL", "60")
	t.Setenv("REQUEST_BUDGET", "100")

	cfg, err := NewConfiguration()
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.DryRun || !cfg.Debug || cfg.BatchSize != 50 ||
		!slices.Equal(cfg.DomainFilter, []string{"a.se", "b.se"}) ||
		!slices.Equal(cfg.ExcludeDomains, []string{"x.a.se"}) ||
		cfg.MaxFailCount != 3 || cfg.ZoneCacheTTL != 60 ||
		cfg.RequestBudget != 100 {
		t.Fatalf("cfg = %+v", *cfg)
	}
}

func TestNewConfigurationErrors(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		want string
	}{
		{"missing key", map[string]string{}, "HOSTUP_API_KEY"},
		{
			"empty key",
			map[string]string{"HOSTUP_API_KEY": ""},
			"HOSTUP_API_KEY is empty",
		},
		{
			"batch too large",
			map[string]string{"HOSTUP_API_KEY": "k", "BATCH_SIZE": "1001"},
			"BATCH_SIZE must be between 1 and 1000",
		},
		{
			"batch zero",
			map[string]string{"HOSTUP_API_KEY": "k", "BATCH_SIZE": "0"},
			"BATCH_SIZE must be between 1 and 1000",
		},
		{
			"budget too large",
			map[string]string{
				"HOSTUP_API_KEY": "k",
				"REQUEST_BUDGET": "301",
			},
			"REQUEST_BUDGET must be between 1 and 300",
		},
		{
			"budget zero",
			map[string]string{
				"HOSTUP_API_KEY": "k",
				"REQUEST_BUDGET": "0",
			},
			"REQUEST_BUDGET must be between 1 and 300",
		},
		{
			"negative cache",
			map[string]string{
				"HOSTUP_API_KEY": "k",
				"ZONE_CACHE_TTL": "-1",
			},
			"ZONE_CACHE_TTL must not be negative",
		},
		{
			"bad regexp",
			map[string]string{
				"HOSTUP_API_KEY":       "k",
				"REGEXP_DOMAIN_FILTER": "(",
			},
			"REGEXP_DOMAIN_FILTER:",
		},
		{
			"bad exclusion regexp",
			map[string]string{
				"HOSTUP_API_KEY":                 "k",
				"REGEXP_DOMAIN_FILTER_EXCLUSION": "[",
			},
			"REGEXP_DOMAIN_FILTER_EXCLUSION:",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clearEnv(t)
			for k, v := range tt.env {
				t.Setenv(k, v)
			}
			_, err := NewConfiguration()
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestGetDomainFilter(t *testing.T) {
	tests := []struct {
		name  string
		cfg   Configuration
		match map[string]bool
	}{
		{
			name:  "none",
			cfg:   Configuration{},
			match: map[string]bool{"a.se": true, "b.se": true},
		},
		{
			name: "plain",
			cfg: Configuration{
				DomainFilter:   []string{"a.se"},
				ExcludeDomains: []string{"x.a.se"},
			},
			match: map[string]bool{
				"a.se": true, "w.a.se": true, "x.a.se": false,
				"b.se": false,
			},
		},
		{
			name: "regexp wins",
			cfg: Configuration{
				DomainFilter:         []string{"b.se"},
				RegexDomainFilter:    `a\.se$`,
				RegexDomainExclusion: `^x\.`,
			},
			match: map[string]bool{
				"a.se": true, "x.a.se": false, "b.se": false,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			df := GetDomainFilter(tt.cfg)
			for d, want := range tt.match {
				if got := df.Match(d); got != want {
					t.Errorf("Match(%q) = %v, want %v", d, got, want)
				}
			}
		})
	}
}
