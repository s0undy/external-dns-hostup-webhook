// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 s0undy

package metrics

import (
	"errors"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
)

type fakeBudget struct{ reset time.Time }

func (fakeBudget) Limit() int           { return 300 }
func (fakeBudget) Remaining() int       { return 42 }
func (b fakeBudget) ResetAt() time.Time { return b.reset }

// gathered returns the value of each series as "name{label}" -> value.
// Histograms report their sample count.
func gathered(t *testing.T, reg *prometheus.Registry) map[string]float64 {
	t.Helper()
	families, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]float64{}
	for _, f := range families {
		for _, m := range f.GetMetric() {
			key := f.GetName()
			for _, l := range m.GetLabel() {
				key += "{" + l.GetValue() + "}"
			}
			out[key] = value(f.GetType(), m)
		}
	}
	return out
}

func value(typ dto.MetricType, m *dto.Metric) float64 {
	switch typ {
	case dto.MetricType_COUNTER:
		return m.GetCounter().GetValue()
	case dto.MetricType_GAUGE:
		return m.GetGauge().GetValue()
	case dto.MetricType_HISTOGRAM:
		return float64(m.GetHistogram().GetSampleCount())
	}
	return -1
}

func TestMetrics(t *testing.T) {
	m := New()
	m.ObserveRequest("get_zones", 120*time.Millisecond, nil)
	m.ObserveRequest("get_zones", 80*time.Millisecond, errors.New("x"))
	m.SetFilteredOutZones(2)
	m.SetSkippedRecords("a.se", 3)
	m.SetZoneRecords("a.se", 150, 200)
	m.RegisterBudget(fakeBudget{reset: time.Unix(1700000000, 0)})

	got := gathered(t, m.Registry())
	want := map[string]float64{
		"successful_api_calls_total{get_zones}": 1,
		"failed_api_calls_total{get_zones}":     1,
		"api_delay_hist{get_zones}":             2,
		"filtered_out_zones":                    2,
		"skipped_records{a.se}":                 3,
		"zone_records{a.se}":                    150,
		"zone_record_limit{a.se}":               200,
		"ratelimit_limit":                       300,
		"ratelimit_remaining":                   42,
		"ratelimit_reset_seconds":               1700000000,
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %v, want %v", k, got[k], v)
		}
	}
	if _, ok := got["go_goroutines"]; !ok {
		t.Error("Go collector not registered")
	}
}

func TestBudgetResetZero(t *testing.T) {
	m := New()
	m.RegisterBudget(fakeBudget{})
	got := gathered(t, m.Registry())
	if v, ok := got["ratelimit_reset_seconds"]; !ok || v != 0 {
		t.Fatalf("ratelimit_reset_seconds = %v, %v", v, ok)
	}
}
