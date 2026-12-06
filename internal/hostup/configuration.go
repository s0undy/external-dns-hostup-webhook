// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 s0undy

// Package hostup holds the provider configuration.
package hostup

import (
	"errors"
	"fmt"
	"log/slog"
	"regexp"

	"git.josefssonit.se/s0undy/external-dns-hostup-webhook/internal/hostup/api"
	"github.com/codingconcepts/env"
	"sigs.k8s.io/external-dns/endpoint"
)

// MaxBatchSize is the largest zone page HostUp serves.
const MaxBatchSize = 1000

// Configuration is the provider configuration, read from the environment.
type Configuration struct {
	// HostUp API key.
	APIKey string `env:"HOSTUP_API_KEY" required:"true"`
	// If true, changes are logged but not applied.
	DryRun bool `env:"DRY_RUN" default:"false"`
	// Enables debug logging.
	Debug bool `env:"HOSTUP_DEBUG" default:"false"`
	// Zones fetched per request.
	BatchSize int `env:"BATCH_SIZE" default:"1000"`
	// Domain filter.
	DomainFilter []string `env:"DOMAIN_FILTER"`
	// Excluded domains.
	ExcludeDomains []string `env:"EXCLUDE_DOMAIN_FILTER"`
	// Regular expression for the domain filter.
	RegexDomainFilter string `env:"REGEXP_DOMAIN_FILTER"`
	// Regular expression for excluded domains.
	RegexDomainExclusion string `env:"REGEXP_DOMAIN_FILTER_EXCLUSION"`
	// Consecutive failed record reads before the process exits. Zero or
	// negative disables it.
	MaxFailCount int `env:"MAX_FAIL_COUNT" default:"-1"`
	// Zone cache TTL in seconds; zero disables the cache.
	ZoneCacheTTL int `env:"ZONE_CACHE_TTL" default:"0"`
	// API requests allowed per budget window.
	RequestBudget int `env:"REQUEST_BUDGET" default:"300"`
}

// NewConfiguration reads and validates the configuration.
func NewConfiguration() (*Configuration, error) {
	cfg := &Configuration{}
	if err := env.Set(cfg); err != nil {
		return nil, err
	}
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

func (c *Configuration) validate() error {
	var errs []error
	if c.APIKey == "" {
		errs = append(errs, errors.New("HOSTUP_API_KEY is empty"))
	}
	if c.BatchSize < 1 || c.BatchSize > MaxBatchSize {
		errs = append(errs, fmt.Errorf(
			"BATCH_SIZE must be between 1 and %d, got %d",
			MaxBatchSize, c.BatchSize))
	}
	if c.RequestBudget < 1 || c.RequestBudget > api.DefaultBudgetLimit {
		errs = append(errs, fmt.Errorf(
			"REQUEST_BUDGET must be between 1 and %d, got %d",
			api.DefaultBudgetLimit, c.RequestBudget))
	}
	if c.ZoneCacheTTL < 0 {
		errs = append(errs, fmt.Errorf(
			"ZONE_CACHE_TTL must not be negative, got %d",
			c.ZoneCacheTTL))
	}
	for name, re := range map[string]string{
		"REGEXP_DOMAIN_FILTER":           c.RegexDomainFilter,
		"REGEXP_DOMAIN_FILTER_EXCLUSION": c.RegexDomainExclusion,
	} {
		if _, err := regexp.Compile(re); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
		}
	}
	return errors.Join(errs...)
}

// GetDomainFilter builds the domain filter. If REGEXP_DOMAIN_FILTER is set,
// the plain filters are ignored. The configuration must have been
// validated.
func GetDomainFilter(c Configuration) *endpoint.DomainFilter {
	if c.RegexDomainFilter != "" {
		slog.Info("using regexp domain filter",
			"filter", c.RegexDomainFilter,
			"exclusion", c.RegexDomainExclusion)
		return endpoint.NewRegexDomainFilter(
			regexp.MustCompile(c.RegexDomainFilter),
			regexp.MustCompile(c.RegexDomainExclusion),
		)
	}
	if len(c.DomainFilter) > 0 || len(c.ExcludeDomains) > 0 {
		slog.Info("using domain filter", "filter", c.DomainFilter,
			"exclusion", c.ExcludeDomains)
	} else {
		slog.Info("using no domain filter")
	}
	return endpoint.NewDomainFilterWithExclusions(c.DomainFilter,
		c.ExcludeDomains)
}
