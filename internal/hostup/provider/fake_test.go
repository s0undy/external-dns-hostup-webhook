// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 s0undy

package provider

import (
	"context"
	"fmt"
	"strings"
	"time"

	"git.josefssonit.se/s0undy/external-dns-hostup-webhook/internal/hostup"
	"git.josefssonit.se/s0undy/external-dns-hostup-webhook/internal/hostup/api"
)

// fakeClient is an in-memory HostUp API. It mimics the observed behaviour:
// full names in responses, duplicate creates return the existing record,
// an update that equals another record deletes the edited one, a CNAME
// cannot share its name (409), and TLSA data is stored in lower case and
// in one piece.
type fakeClient struct {
	zones   []api.Zone
	records map[string][]api.Record
	nextID  int

	// calls lists every call as "method zone [record]".
	calls []string
	// errs makes the call with this description fail.
	errs map[string]error
}

func newFakeClient(zones ...api.Zone) *fakeClient {
	return &fakeClient{
		zones:   zones,
		records: map[string][]api.Record{},
		errs:    map[string]error{},
	}
}

func (f *fakeClient) record(call string) error {
	f.calls = append(f.calls, call)
	return f.errs[call]
}

func (f *fakeClient) zoneName(zoneID string) string {
	for _, z := range f.zones {
		if z.ID == zoneID {
			return z.Name
		}
	}
	return ""
}

// add stores a record directly, as if made outside the webhook.
func (f *fakeClient) add(zoneID string, r api.Record) {
	if r.ID == "" {
		f.nextID++
		r.ID = fmt.Sprintf("drr_%d", f.nextID)
	}
	f.records[zoneID] = append(f.records[zoneID], r)
}

func (f *fakeClient) ListZones(_ context.Context, _ int) ([]api.Zone,
	error,
) {
	if err := f.record("ListZones"); err != nil {
		return nil, err
	}
	return f.zones, nil
}

func (f *fakeClient) ListRecords(_ context.Context, zoneID string,
) (*api.ZoneRecords, error) {
	if err := f.record("ListRecords " + zoneID); err != nil {
		return nil, err
	}
	recs := append([]api.Record(nil), f.records[zoneID]...)
	return &api.ZoneRecords{
		Zone: api.ZoneInfo{
			ID: zoneID, Name: f.zoneName(zoneID),
			TotalRecordCount: len(recs), LiveRecordLimit: 200,
		},
		Records: recs,
	}, nil
}

func (f *fakeClient) fullName(zoneID, name string) string {
	zn := f.zoneName(zoneID)
	if name == "@" || name == "" {
		return zn
	}
	return name + "." + zn
}

func (f *fakeClient) toRecord(zoneID string, in api.RecordInput,
) api.Record {
	r := api.Record{
		Type: in.Type, Name: f.fullName(zoneID, in.Name),
		Value: strings.TrimSuffix(in.Value, "."), TTL: in.TTL,
		Priority: in.Priority,
	}
	if in.Type == "SRV" && in.Weight != nil && in.Port != nil {
		r.Value = fmt.Sprintf("%d %d %s", *in.Weight, *in.Port, r.Value)
	}
	if f := strings.Fields(in.Value); in.Type == "TLSA" && len(f) > 3 {
		r.Value = strings.Join(f[:3], " ") + " " +
			strings.ToLower(strings.Join(f[3:], ""))
	}
	return r
}

// conflict returns HostUp's 409 for a CNAME at the apex or a CNAME
// sharing its name with another record.
func (f *fakeClient) conflict(zoneID string, r api.Record,
	skipID string,
) error {
	err := &api.Error{Status: 409, Code: "dns_conflict"}
	if r.Type == "CNAME" && r.Name == f.zoneName(zoneID) {
		return err
	}
	for _, x := range f.records[zoneID] {
		if x.ID != skipID && x.Name == r.Name &&
			(x.Type == "CNAME" || r.Type == "CNAME") {
			return err
		}
	}
	return nil
}

func (f *fakeClient) find(zoneID string, r api.Record, skipID string) int {
	for i, x := range f.records[zoneID] {
		if x.ID != skipID && x.Type == r.Type && x.Name == r.Name &&
			x.Value == r.Value {
			return i
		}
	}
	return -1
}

func (f *fakeClient) CreateRecord(_ context.Context, zoneID string,
	in api.RecordInput,
) (*api.Record, error) {
	if err := f.record(fmt.Sprintf("CreateRecord %s %s %s %s", zoneID,
		in.Type, in.Name, in.Value)); err != nil {
		return nil, err
	}
	r := f.toRecord(zoneID, in)
	if i := f.find(zoneID, r, ""); i >= 0 {
		existing := f.records[zoneID][i]
		return &existing, nil
	}
	if err := f.conflict(zoneID, r, ""); err != nil {
		return nil, err
	}
	f.add(zoneID, r)
	created := f.records[zoneID][len(f.records[zoneID])-1]
	return &created, nil
}

func (f *fakeClient) UpdateRecord(_ context.Context, zoneID,
	recordID string, in api.RecordInput,
) (*api.Record, error) {
	if err := f.record(fmt.Sprintf("UpdateRecord %s %s %s %s %s", zoneID,
		recordID, in.Type, in.Name, in.Value)); err != nil {
		return nil, err
	}
	recs := f.records[zoneID]
	idx := -1
	for i, x := range recs {
		if x.ID == recordID {
			idx = i
		}
	}
	if idx < 0 {
		return nil, &api.Error{Status: 404, Code: "dns_record_not_found"}
	}
	r := f.toRecord(zoneID, in)
	r.ID = recordID
	if j := f.find(zoneID, r, recordID); j >= 0 {
		other := recs[j]
		f.records[zoneID] = append(recs[:idx], recs[idx+1:]...)
		return &other, nil
	}
	if err := f.conflict(zoneID, r, recordID); err != nil {
		return nil, err
	}
	recs[idx] = r
	return &r, nil
}

func (f *fakeClient) DeleteRecord(_ context.Context, zoneID,
	recordID string,
) error {
	if err := f.record(fmt.Sprintf("DeleteRecord %s %s", zoneID,
		recordID)); err != nil {
		return err
	}
	recs := f.records[zoneID]
	for i, x := range recs {
		if x.ID == recordID {
			f.records[zoneID] = append(recs[:i], recs[i+1:]...)
			return nil
		}
	}
	return nil
}

type fakeMetrics struct {
	filteredOut int
	skipped     map[string]int
	zoneRecords map[string][2]int
}

func newFakeMetrics() *fakeMetrics {
	return &fakeMetrics{
		skipped:     map[string]int{},
		zoneRecords: map[string][2]int{},
	}
}

func (m *fakeMetrics) SetFilteredOutZones(n int) { m.filteredOut = n }

func (m *fakeMetrics) SetSkippedRecords(zone string, n int) {
	m.skipped[zone] = n
}

func (m *fakeMetrics) SetZoneRecords(zone string, count, limit int) {
	m.zoneRecords[zone] = [2]int{count, limit}
}

type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time          { return c.t }
func (c *fakeClock) advance(d time.Duration) { c.t = c.t.Add(d) }

// newTestProvider returns a provider over client with a fake clock and a
// fatal function that records instead of exiting.
func newTestProvider(
	cfg hostup.Configuration, client *fakeClient,
) (*HostUpProvider, *fakeMetrics, *fakeClock, *[]string) {
	if cfg.BatchSize == 0 {
		cfg.BatchSize = 1000
	}
	m := newFakeMetrics()
	p := New(&cfg, client, m)
	clock := &fakeClock{t: time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)}
	p.now = clock.now
	var fatals []string
	p.fatal = func(msg string, _ ...any) { fatals = append(fatals, msg) }
	return p, m, clock, &fatals
}

func intp(i int) *int { return &i }
