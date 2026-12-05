// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 s0undy

// Package provider implements the ExternalDNS provider for HostUp.
package provider

import (
	"context"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"

	"git.josefssonit.se/s0undy/external-dns-hostup-webhook/internal/hostup"
	"git.josefssonit.se/s0undy/external-dns-hostup-webhook/internal/hostup/api"
	"sigs.k8s.io/external-dns/endpoint"
	"sigs.k8s.io/external-dns/provider"
)

// snapshotTTL is how long records read by Records are reused by
// ApplyChanges. ExternalDNS calls ApplyChanges right after Records, so
// this saves one request per zone and sync.
const snapshotTTL = 30 * time.Second

// apiClient is the part of the HostUp client the provider uses.
type apiClient interface {
	ListZones(ctx context.Context, pageSize int) ([]api.Zone, error)
	ListRecords(ctx context.Context, zoneID string) (*api.ZoneRecords,
		error)
	CreateRecord(ctx context.Context, zoneID string,
		in api.RecordInput) (*api.Record, error)
	UpdateRecord(ctx context.Context, zoneID, recordID string,
		in api.RecordInput) (*api.Record, error)
	DeleteRecord(ctx context.Context, zoneID, recordID string) error
}

// metricsSink is the part of the metrics the provider reports to.
type metricsSink interface {
	SetFilteredOutZones(n int)
	SetSkippedRecords(zone string, n int)
	SetZoneRecords(zone string, count, limit int)
}

// zone is a HostUp zone with its name in punycode.
type zone struct {
	id   string
	name string
}

// snapshot is the zones and records read at one point in time.
type snapshot struct {
	at      time.Time
	zones   []zone
	records map[string][]api.Record
}

// HostUpProvider is the ExternalDNS provider for HostUp.
type HostUpProvider struct {
	provider.BaseProvider

	client       apiClient
	metrics      metricsSink
	domainFilter *endpoint.DomainFilter
	dryRun       bool
	batchSize    int
	maxFailCount int
	zoneCacheTTL time.Duration

	now   func() time.Time
	fatal func(msg string, args ...any)

	// mu serialises Records and ApplyChanges and guards the fields below.
	mu             sync.Mutex
	failCount      int
	zoneCache      []zone
	zoneCacheUntil time.Time
	snap           *snapshot
}

// New returns a provider using client. The configuration must have been
// validated.
func New(
	cfg *hostup.Configuration, client apiClient, metrics metricsSink,
) *HostUpProvider {
	if cfg.MaxFailCount > 0 {
		slog.Info("maximum fail count set", "count", cfg.MaxFailCount)
	}
	if cfg.ZoneCacheTTL > 0 {
		slog.Info("zone cache enabled", "ttl_seconds", cfg.ZoneCacheTTL)
	}
	return &HostUpProvider{
		client:       client,
		metrics:      metrics,
		domainFilter: hostup.GetDomainFilter(*cfg),
		dryRun:       cfg.DryRun,
		batchSize:    cfg.BatchSize,
		maxFailCount: cfg.MaxFailCount,
		zoneCacheTTL: time.Duration(cfg.ZoneCacheTTL) * time.Second,
		now:          time.Now,
		fatal: func(msg string, args ...any) {
			slog.Error(msg, args...)
			os.Exit(1)
		},
	}
}

// GetDomainFilter returns the domain filter ExternalDNS negotiates.
func (p *HostUpProvider) GetDomainFilter() endpoint.DomainFilterInterface {
	return p.domainFilter
}

// Records returns the records of every zone passing the domain filter.
func (p *HostUpProvider) Records(
	ctx context.Context,
) ([]*endpoint.Endpoint, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	snap, err := p.readSnapshot(ctx)
	if err != nil {
		p.incFailCount()
		return nil, err
	}
	p.resetFailCount()

	eps := []*endpoint.Endpoint{}
	for _, z := range snap.zones {
		zeps, skipped := recordsToEndpoints(z.name, snap.records[z.id])
		p.metrics.SetSkippedRecords(z.name, skipped)
		eps = append(eps, zeps...)
	}
	if slog.Default().Enabled(ctx, slog.LevelDebug) {
		for _, ep := range eps {
			slog.Debug("current endpoint", "name", ep.DNSName,
				"type", ep.RecordType, "ttl", ep.RecordTTL,
				"targets", ep.Targets.String())
		}
	}
	return eps, nil
}

// AdjustEndpoints brings desired endpoints into the form Records returns:
// punycode names, no trailing dots, unquoted TXT values, canonical TLSA
// values, the alias property only on non-apex CNAMEs and TTLs in the
// range HostUp accepts.
func (p *HostUpProvider) AdjustEndpoints(
	endpoints []*endpoint.Endpoint,
) ([]*endpoint.Endpoint, error) {
	// ExternalDNS calls Records right before, so the snapshot tells
	// which names are a zone apex.
	p.mu.Lock()
	var zones []zone
	if p.snap != nil {
		zones = p.snap.zones
	}
	p.mu.Unlock()

	for _, ep := range endpoints {
		ep.DNSName = strings.ToLower(normalizeHost(ep.DNSName))
		if ep.RecordType == endpoint.RecordTypeCNAME {
			adjustAlias(ep, zones)
		}
		if ttl := clampTTL(ep.RecordTTL); ttl != ep.RecordTTL {
			slog.Info("TTL out of range, clamped", "name", ep.DNSName,
				"type", ep.RecordType, "ttl", ep.RecordTTL, "used", ttl)
			ep.RecordTTL = ttl
		}
		for i, t := range ep.Targets {
			ep.Targets[i] = adjustTarget(ep.RecordType, t)
		}
	}
	return endpoints, nil
}

// readSnapshot reads the zones and their records and keeps them for
// ApplyChanges.
func (p *HostUpProvider) readSnapshot(ctx context.Context) (*snapshot,
	error,
) {
	zones, err := p.zones(ctx)
	if err != nil {
		return nil, err
	}
	snap := &snapshot{
		at:      p.now(),
		zones:   zones,
		records: make(map[string][]api.Record, len(zones)),
	}
	for _, z := range zones {
		zr, err := p.client.ListRecords(ctx, z.id)
		if err != nil {
			return nil, err
		}
		snap.records[z.id] = zr.Records
		p.checkRecordLimit(z.name, zr.Zone)
	}
	p.snap = snap
	return snap, nil
}

// checkRecordLimit reports how close a zone is to the number of records
// HostUp publishes.
func (p *HostUpProvider) checkRecordLimit(name string, info api.ZoneInfo) {
	p.metrics.SetZoneRecords(name, info.TotalRecordCount,
		info.LiveRecordLimit)
	if info.ExceedsLiveRecordLimit ||
		(info.LiveRecordLimit > 0 &&
			info.TotalRecordCount > info.LiveRecordLimit) {
		slog.Warn("zone has more records than HostUp publishes; "+
			"some records are not served", "zone", name,
			"records", info.TotalRecordCount,
			"limit", info.LiveRecordLimit)
	}
}

// zones returns the zones passing the domain filter, from the cache when
// it is enabled and fresh.
func (p *HostUpProvider) zones(ctx context.Context) ([]zone, error) {
	if p.zoneCache != nil && p.now().Before(p.zoneCacheUntil) {
		slog.Debug("using cached zones",
			"expires", p.zoneCacheUntil.Format(time.RFC3339))
		return p.zoneCache, nil
	}
	all, err := p.client.ListZones(ctx, p.batchSize)
	if err != nil {
		return nil, err
	}
	zones := make([]zone, 0, len(all))
	filteredOut := 0
	for _, z := range all {
		name := strings.ToLower(toASCII(z.Name))
		if !p.domainFilter.Match(name) {
			filteredOut++
			continue
		}
		zones = append(zones, zone{id: z.ID, name: name})
	}
	p.metrics.SetFilteredOutZones(filteredOut)
	slog.Debug("read zones", "zones", len(all),
		"filtered_out", filteredOut)
	if p.zoneCacheTTL > 0 {
		p.zoneCache = zones
		p.zoneCacheUntil = p.now().Add(p.zoneCacheTTL)
	}
	return zones, nil
}

func (p *HostUpProvider) incFailCount() {
	if p.maxFailCount <= 0 {
		return
	}
	p.failCount++
	if p.failCount >= p.maxFailCount {
		p.fatal("failure count reached, shutting down",
			"count", p.failCount)
	}
}

func (p *HostUpProvider) resetFailCount() {
	p.failCount = 0
}
