// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 s0undy

// Package metrics holds the webhook's Prometheus metrics.
package metrics

import (
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
)

// Budget is the view of the request budget the metrics need.
type Budget interface {
	Limit() int
	Remaining() int
	ResetAt() time.Time
}

// Metrics holds the webhook's metrics and their registry.
type Metrics struct {
	registry *prometheus.Registry

	successfulCalls *prometheus.CounterVec
	failedCalls     *prometheus.CounterVec
	apiDelay        *prometheus.HistogramVec

	filteredOutZones prometheus.Gauge
	skippedRecords   *prometheus.GaugeVec
	zoneRecords      *prometheus.GaugeVec
	zoneRecordLimit  *prometheus.GaugeVec
}

// New creates the metrics and registers them in a new registry.
func New() *Metrics {
	m := &Metrics{
		registry: prometheus.NewRegistry(),
		successfulCalls: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "successful_api_calls_total",
			Help: "The number of successful HostUp API calls",
		}, []string{"action"}),
		failedCalls: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "failed_api_calls_total",
			Help: "The number of HostUp API calls that returned an error",
		}, []string{"action"}),
		apiDelay: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: "api_delay_hist",
			Help: "Histogram of the delay (ms) when calling the " +
				"HostUp API",
			Buckets: []float64{10, 100, 250, 500, 1000, 1500, 2000},
		}, []string{"action"}),
		filteredOutZones: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "filtered_out_zones",
			Help: "The number of zones excluded by the domain filter",
		}),
		skippedRecords: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "skipped_records",
			Help: "The number of skipped records per zone",
		}, []string{"zone"}),
		zoneRecords: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "zone_records",
			Help: "The number of customer records per zone",
		}, []string{"zone"}),
		zoneRecordLimit: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "zone_record_limit",
			Help: "The number of records HostUp publishes per zone",
		}, []string{"zone"}),
	}
	m.registry.MustRegister(
		m.successfulCalls, m.failedCalls, m.apiDelay,
		m.filteredOutZones, m.skippedRecords, m.zoneRecords,
		m.zoneRecordLimit,
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
	)
	return m
}

// Registry returns the registry the metrics are registered in.
func (m *Metrics) Registry() *prometheus.Registry {
	return m.registry
}

// ObserveRequest records one HostUp API call.
func (m *Metrics) ObserveRequest(
	action string, duration time.Duration, err error,
) {
	if err != nil {
		m.failedCalls.WithLabelValues(action).Inc()
	} else {
		m.successfulCalls.WithLabelValues(action).Inc()
	}
	m.apiDelay.WithLabelValues(action).Observe(
		float64(duration.Milliseconds()))
}

// SetFilteredOutZones sets the number of zones the domain filter excluded.
func (m *Metrics) SetFilteredOutZones(n int) {
	m.filteredOutZones.Set(float64(n))
}

// SetSkippedRecords sets the number of records of a zone that were not
// returned to ExternalDNS.
func (m *Metrics) SetSkippedRecords(zone string, n int) {
	m.skippedRecords.WithLabelValues(zone).Set(float64(n))
}

// SetZoneRecords sets a zone's record count and HostUp's published-record
// limit for it.
func (m *Metrics) SetZoneRecords(zone string, count, limit int) {
	m.zoneRecords.WithLabelValues(zone).Set(float64(count))
	m.zoneRecordLimit.WithLabelValues(zone).Set(float64(limit))
}

// RegisterBudget exports the request budget as the ratelimit_* gauges.
func (m *Metrics) RegisterBudget(b Budget) {
	m.registry.MustRegister(
		prometheus.NewGaugeFunc(prometheus.GaugeOpts{
			Name: "ratelimit_limit",
			Help: "The number of API calls allowed per budget window",
		}, func() float64 { return float64(b.Limit()) }),
		prometheus.NewGaugeFunc(prometheus.GaugeOpts{
			Name: "ratelimit_remaining",
			Help: "The number of API calls left in the budget window",
		}, func() float64 { return float64(b.Remaining()) }),
		prometheus.NewGaugeFunc(prometheus.GaugeOpts{
			Name: "ratelimit_reset_seconds",
			Help: "UNIX timestamp when the oldest counted call leaves " +
				"the budget window, 0 if none is counted",
		}, func() float64 {
			t := b.ResetAt()
			if t.IsZero() {
				return 0
			}
			return float64(t.Unix())
		}),
	)
}
