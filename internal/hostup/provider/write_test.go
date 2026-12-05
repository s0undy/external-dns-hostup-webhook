// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 s0undy

package provider

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"git.josefssonit.se/s0undy/external-dns-hostup-webhook/internal/hostup"
	"git.josefssonit.se/s0undy/external-dns-hostup-webhook/internal/hostup/api"
	"sigs.k8s.io/external-dns/endpoint"
	"sigs.k8s.io/external-dns/plan"
)

func ep(name, typ string, ttl int, targets ...string) *endpoint.Endpoint {
	return endpoint.NewEndpointWithTTL(name, typ, endpoint.TTL(ttl),
		targets...)
}

// writes returns the client calls that change records.
func writes(c *fakeClient) []string {
	var out []string
	for _, call := range c.calls {
		if !strings.HasPrefix(call, "List") {
			out = append(out, call)
		}
	}
	return out
}

// aliasEp returns a CNAME endpoint with the alias property.
func aliasEp(name string, ttl int, targets ...string) *endpoint.Endpoint {
	return ep(name, "CNAME", ttl, targets...).
		WithAliasProperty(endpoint.AliasTrue)
}

func zoneA() *fakeClient {
	return newFakeClient(api.Zone{ID: "za", Name: "a.se"})
}

func TestApplyChanges(t *testing.T) {
	tests := []struct {
		name    string
		records []api.Record
		changes plan.Changes
		want    []string
		// wantInputs checks the bodies of the creates and updates.
		wantInputs []api.RecordInput
	}{
		{
			name: "create several values",
			changes: plan.Changes{Create: []*endpoint.Endpoint{
				ep("www.a.se", "A", 0, "192.0.2.1", "192.0.2.2"),
			}},
			want: []string{
				"CreateRecord za A www 192.0.2.1",
				"CreateRecord za A www 192.0.2.2",
			},
			wantInputs: []api.RecordInput{
				{Type: "A", Name: "www", Value: "192.0.2.1", TTL: 3600},
				{Type: "A", Name: "www", Value: "192.0.2.2", TTL: 3600},
			},
		},
		{
			name: "create apex CNAME as ALIAS",
			changes: plan.Changes{Create: []*endpoint.Endpoint{
				ep("a.se", "CNAME", 300, "lb.example.net"),
			}},
			want: []string{"CreateRecord za ALIAS @ lb.example.net"},
			wantInputs: []api.RecordInput{{
				Type: "ALIAS", Name: "@", Value: "lb.example.net",
				TTL: 300,
			}},
		},
		{
			name: "create MX, SRV and TXT",
			changes: plan.Changes{Create: []*endpoint.Endpoint{
				ep("a.se", "MX", 300, "10 mx.a.se."),
				ep("_sip._tcp.a.se", "SRV", 300, "1 2 5060 sip.a.se."),
				ep("t.a.se", "TXT", 300, `"heritage=external-dns"`),
			}},
			want: []string{
				"CreateRecord za MX @ mx.a.se",
				"CreateRecord za SRV _sip._tcp sip.a.se",
				"CreateRecord za TXT t heritage=external-dns",
			},
			wantInputs: []api.RecordInput{
				{
					Type: "MX", Name: "@", Value: "mx.a.se", TTL: 300,
					Priority: intp(10),
				},
				{
					Type: "SRV", Name: "_sip._tcp", Value: "sip.a.se",
					TTL: 300, Priority: intp(1), Weight: intp(2),
					Port: intp(5060),
				},
				{
					Type: "TXT", Name: "t", Value: "heritage=external-dns",
					TTL: 300,
				},
			},
		},
		{
			name: "create TLSA",
			changes: plan.Changes{Create: []*endpoint.Endpoint{
				ep("_443._tcp.a.se", "TLSA", 300, "3 1 1 "+sha256),
			}},
			want: []string{
				"CreateRecord za TLSA _443._tcp 3 1 1 " + sha256,
			},
		},
		{
			name: "create CNAME with alias property as ALIAS",
			changes: plan.Changes{Create: []*endpoint.Endpoint{
				aliasEp("x.a.se", 300, "lb.example.net"),
			}},
			want: []string{"CreateRecord za ALIAS x lb.example.net"},
		},
		{
			name: "update CNAME to ALIAS in place",
			records: []api.Record{
				{
					ID: "r1", Type: "CNAME", Name: "x.a.se",
					Value: "lb.example.net", TTL: 300,
				},
			},
			changes: plan.Changes{UpdateNew: []*endpoint.Endpoint{
				aliasEp("x.a.se", 300, "lb.example.net"),
			}},
			want: []string{
				"UpdateRecord za r1 ALIAS x lb.example.net",
			},
		},
		{
			name: "update ALIAS to CNAME in place",
			records: []api.Record{
				{
					ID: "r1", Type: "ALIAS", Name: "x.a.se",
					Value: "lb.example.net", TTL: 300,
				},
			},
			changes: plan.Changes{UpdateNew: []*endpoint.Endpoint{
				ep("x.a.se", "CNAME", 300, "lb.example.net"),
			}},
			want: []string{
				"UpdateRecord za r1 CNAME x lb.example.net",
			},
		},
		{
			name: "create only missing values",
			records: []api.Record{
				{
					ID: "r1", Type: "A", Name: "www.a.se",
					Value: "192.0.2.1", TTL: 300,
				},
			},
			changes: plan.Changes{Create: []*endpoint.Endpoint{
				ep("www.a.se", "A", 300, "192.0.2.1", "192.0.2.2"),
			}},
			want: []string{"CreateRecord za A www 192.0.2.2"},
		},
		{
			name: "update rewrites a changed value in place",
			records: []api.Record{
				{
					ID: "r1", Type: "A", Name: "www.a.se",
					Value: "192.0.2.1", TTL: 300,
				},
				{
					ID: "r2", Type: "A", Name: "www.a.se",
					Value: "192.0.2.2", TTL: 300,
				},
				{
					ID: "r3", Type: "A", Name: "www.a.se",
					Value: "192.0.2.3", TTL: 300,
				},
			},
			changes: plan.Changes{UpdateNew: []*endpoint.Endpoint{
				ep("www.a.se", "A", 300, "192.0.2.2", "192.0.2.3",
					"192.0.2.4"),
			}},
			want: []string{"UpdateRecord za r1 A www 192.0.2.4"},
		},
		{
			name: "update TTL only",
			records: []api.Record{
				{
					ID: "r1", Type: "A", Name: "www.a.se",
					Value: "192.0.2.1", TTL: 300,
				},
				{
					ID: "r2", Type: "A", Name: "www.a.se",
					Value: "192.0.2.2", TTL: 600,
				},
			},
			changes: plan.Changes{UpdateNew: []*endpoint.Endpoint{
				ep("www.a.se", "A", 600, "192.0.2.1", "192.0.2.2"),
			}},
			want: []string{"UpdateRecord za r1 A www 192.0.2.1"},
			wantInputs: []api.RecordInput{
				{Type: "A", Name: "www", Value: "192.0.2.1", TTL: 600},
			},
		},
		{
			name: "update without TTL keeps the current one",
			records: []api.Record{
				{
					ID: "r1", Type: "CNAME", Name: "c.a.se",
					Value: "old.example.com", TTL: 120,
				},
			},
			changes: plan.Changes{UpdateNew: []*endpoint.Endpoint{
				ep("c.a.se", "CNAME", 0, "new.example.com."),
			}},
			want: []string{
				"UpdateRecord za r1 CNAME c new.example.com",
			},
			wantInputs: []api.RecordInput{{
				Type: "CNAME", Name: "c", Value: "new.example.com",
				TTL: 120,
			}},
		},
		{
			name: "update removes and adds values",
			records: []api.Record{
				{
					ID: "r1", Type: "A", Name: "www.a.se",
					Value: "192.0.2.1", TTL: 300,
				},
				{
					ID: "r2", Type: "A", Name: "www.a.se",
					Value: "192.0.2.2", TTL: 300,
				},
				{
					ID: "r3", Type: "A", Name: "x.a.se",
					Value: "192.0.2.1", TTL: 300,
				},
			},
			changes: plan.Changes{UpdateNew: []*endpoint.Endpoint{
				ep("www.a.se", "A", 300, "192.0.2.1"),
				ep("x.a.se", "A", 300, "192.0.2.1", "192.0.2.9"),
			}},
			want: []string{
				"DeleteRecord za r2",
				"CreateRecord za A x 192.0.2.9",
			},
		},
		{
			name: "update removes duplicate values",
			records: []api.Record{
				{
					ID: "r1", Type: "MX", Name: "a.se", Value: "mx.a.se",
					TTL: 300, Priority: intp(10),
				},
				{
					ID: "r2", Type: "MX", Name: "a.se", Value: "mx.a.se",
					TTL: 300, Priority: intp(10),
				},
			},
			changes: plan.Changes{UpdateNew: []*endpoint.Endpoint{
				ep("a.se", "MX", 300, "10 mx.a.se"),
			}},
			want: []string{"DeleteRecord za r2"},
		},
		{
			name: "update of a missing set creates it",
			changes: plan.Changes{UpdateNew: []*endpoint.Endpoint{
				ep("www.a.se", "A", 0, "192.0.2.1"),
			}},
			want: []string{"CreateRecord za A www 192.0.2.1"},
			wantInputs: []api.RecordInput{
				{Type: "A", Name: "www", Value: "192.0.2.1", TTL: 3600},
			},
		},
		{
			name: "delete removes the whole set",
			records: []api.Record{
				{
					ID: "r1", Type: "A", Name: "www.a.se",
					Value: "192.0.2.1", TTL: 300,
				},
				{
					ID: "r2", Type: "A", Name: "www.a.se",
					Value: "192.0.2.5", TTL: 300,
				},
				{
					ID: "r3", Type: "AAAA", Name: "www.a.se",
					Value: "2001:db8::1", TTL: 300,
				},
				{
					ID: "r4", Type: "ALIAS", Name: "a.se",
					Value: "lb.example.net", TTL: 300,
				},
				{
					ID: "r5", Type: "ALIAS", Name: "x.a.se",
					Value: "lb.example.net", TTL: 300,
				},
			},
			changes: plan.Changes{Delete: []*endpoint.Endpoint{
				ep("www.a.se", "A", 300, "192.0.2.1"),
				ep("a.se", "CNAME", 300, "lb.example.net"),
				aliasEp("x.a.se", 300, "lb.example.net"),
				ep("gone.a.se", "A", 300, "192.0.2.1"),
			}},
			want: []string{
				"DeleteRecord za r1", "DeleteRecord za r2",
				"DeleteRecord za r4", "DeleteRecord za r5",
			},
		},
		{
			name: "type change deletes before it creates",
			records: []api.Record{
				{
					ID: "r1", Type: "A", Name: "www.a.se",
					Value: "192.0.2.1", TTL: 300,
				},
			},
			changes: plan.Changes{
				Create: []*endpoint.Endpoint{
					ep("www.a.se", "CNAME", 300, "lb.example.net"),
				},
				Delete: []*endpoint.Endpoint{
					ep("www.a.se", "A", 300, "192.0.2.1"),
				},
			},
			want: []string{
				"DeleteRecord za r1",
				"CreateRecord za CNAME www lb.example.net",
			},
		},
		{
			name: "delete and create of one set",
			records: []api.Record{
				{
					ID: "r1", Type: "TXT", Name: "t.a.se", Value: "old",
					TTL: 300,
				},
			},
			changes: plan.Changes{
				Delete: []*endpoint.Endpoint{
					ep("t.a.se", "TXT", 300, "old"),
				},
				Create: []*endpoint.Endpoint{
					ep("t.a.se", "TXT", 300, "old"),
				},
			},
			want: []string{
				"DeleteRecord za r1", "CreateRecord za TXT t old",
			},
		},
		{
			name: "endpoint outside every zone is skipped",
			changes: plan.Changes{Create: []*endpoint.Endpoint{
				ep("www.b.se", "A", 300, "192.0.2.1"),
			}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := zoneA()
			for _, r := range tt.records {
				c.add("za", r)
			}
			p, _, _, _ := newTestProvider(hostup.Configuration{}, c)
			var inputs []api.RecordInput
			client := &inputRecorder{fakeClient: c, inputs: &inputs}
			p.client = client

			if err := p.ApplyChanges(context.Background(),
				&tt.changes); err != nil {
				t.Fatal(err)
			}
			if got := writes(c); !slices.Equal(got, tt.want) {
				t.Fatalf("calls:\n got %q\nwant %q", got, tt.want)
			}
			if tt.wantInputs == nil {
				return
			}
			if len(inputs) != len(tt.wantInputs) {
				t.Fatalf("inputs = %+v", inputs)
			}
			for i, in := range inputs {
				if !sameInput(in, tt.wantInputs[i]) {
					t.Errorf("input %d = %+v, want %+v", i, in,
						tt.wantInputs[i])
				}
			}
		})
	}
}

// inputRecorder records the bodies of creates and updates.
type inputRecorder struct {
	*fakeClient
	inputs *[]api.RecordInput
}

func (r *inputRecorder) CreateRecord(ctx context.Context, zoneID string,
	in api.RecordInput,
) (*api.Record, error) {
	*r.inputs = append(*r.inputs, in)
	return r.fakeClient.CreateRecord(ctx, zoneID, in)
}

func (r *inputRecorder) UpdateRecord(ctx context.Context, zoneID,
	recordID string, in api.RecordInput,
) (*api.Record, error) {
	*r.inputs = append(*r.inputs, in)
	return r.fakeClient.UpdateRecord(ctx, zoneID, recordID, in)
}

func sameInput(a, b api.RecordInput) bool {
	eq := func(x, y *int) bool {
		return (x == nil && y == nil) || (x != nil && y != nil && *x == *y)
	}
	return a.Type == b.Type && a.Name == b.Name && a.Value == b.Value &&
		a.TTL == b.TTL && eq(a.Priority, b.Priority) &&
		eq(a.Weight, b.Weight) && eq(a.Port, b.Port)
}

func TestApplyChangesRejects(t *testing.T) {
	tests := []struct {
		name string
		ep   *endpoint.Endpoint
		want string
	}{
		{"bad MX", ep("a.se", "MX", 300, "mx.a.se"), "priority host"},
		{
			"bad MX priority", ep("a.se", "MX", 300, "x mx.a.se"),
			"priority",
		},
		{
			"bad SRV", ep("_s._tcp.a.se", "SRV", 300, "1 2 sip.a.se"),
			"priority weight port target",
		},
		{"bad SRV port", ep("_s._tcp.a.se", "SRV", 300,
			"1 2 70000 sip.a.se"), "70000"},
		{
			"TXT with quote", ep("t.a.se", "TXT", 300, `say "hi"`),
			"double quotes",
		},
		{
			"TXT strings with quote",
			ep("t.a.se", "TXT", 300, `"p" q "r"`), "double quotes",
		},
		{
			"wildcard in a label",
			ep("a-*.a.se", "TXT", 300, "heritage=external-dns"),
			"--txt-wildcard-replacement",
		},
		{
			"wildcard below the first label",
			ep("reg-a.*.a.se", "TXT", 300, "heritage=external-dns"),
			"--txt-wildcard-replacement",
		},
		{
			"bad TLSA", ep("_443._tcp.a.se", "TLSA", 300, "3 1 1 ab"),
			"64 hex characters",
		},
		{
			"unsupported type", ep("a.se", "CAA", 300, `0 issue "x"`),
			"not supported",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := zoneA()
			p, _, _, _ := newTestProvider(hostup.Configuration{}, c)
			// A valid change first: nothing may be applied.
			err := p.ApplyChanges(context.Background(), &plan.Changes{
				Create: []*endpoint.Endpoint{
					ep("ok.a.se", "A", 300, "192.0.2.1"), tt.ep,
				},
			})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want %q", err, tt.want)
			}
			if w := writes(c); len(w) != 0 {
				t.Fatalf("calls = %q", w)
			}
		})
	}
}

func TestApplyChangesOrderAndZones(t *testing.T) {
	c := newFakeClient(
		api.Zone{ID: "za", Name: "a.se"},
		api.Zone{ID: "zs", Name: "sub.a.se"},
	)
	c.add("za", api.Record{
		ID: "r1", Type: "A", Name: "old.a.se",
		Value: "192.0.2.1", TTL: 300,
	})
	c.add("zs", api.Record{
		ID: "r2", Type: "A", Name: "www.sub.a.se",
		Value: "192.0.2.1", TTL: 300,
	})
	p, _, _, _ := newTestProvider(hostup.Configuration{}, c)

	err := p.ApplyChanges(context.Background(), &plan.Changes{
		Create: []*endpoint.Endpoint{
			ep("new.sub.a.se", "A", 300, "192.0.2.2"),
		},
		UpdateNew: []*endpoint.Endpoint{
			ep("www.sub.a.se", "A", 300, "192.0.2.3"),
		},
		Delete: []*endpoint.Endpoint{
			ep("old.a.se", "A", 300, "192.0.2.1"),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"DeleteRecord za r1",
		"CreateRecord zs A new 192.0.2.2",
		"UpdateRecord zs r2 A www 192.0.2.3",
	}
	if got := writes(c); !slices.Equal(got, want) {
		t.Fatalf("calls:\n got %q\nwant %q", got, want)
	}
}

func TestApplyChangesStopsAtFirstError(t *testing.T) {
	c := zoneA()
	boom := &api.Error{Status: 409, Code: "dns_conflict"}
	c.errs["CreateRecord za A a 192.0.2.1"] = boom
	p, _, _, _ := newTestProvider(hostup.Configuration{}, c)

	err := p.ApplyChanges(context.Background(), &plan.Changes{
		Create: []*endpoint.Endpoint{
			ep("a.a.se", "A", 300, "192.0.2.1"),
			ep("b.a.se", "A", 300, "192.0.2.1"),
		},
	})
	var apiErr *api.Error
	if !errors.As(err, &apiErr) || apiErr.Code != "dns_conflict" {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(err.Error(), "create record in zone a.se") {
		t.Fatalf("err = %v", err)
	}
	want := []string{"CreateRecord za A a 192.0.2.1"}
	if got := writes(c); !slices.Equal(got, want) {
		t.Fatalf("calls = %q", got)
	}
	if p.snap != nil {
		t.Fatal("snapshot kept after a failed apply")
	}
}

func TestApplyChangesDryRun(t *testing.T) {
	c := zoneA()
	c.add("za", api.Record{
		ID: "r1", Type: "A", Name: "www.a.se",
		Value: "192.0.2.1", TTL: 300,
	})
	p, _, _, _ := newTestProvider(hostup.Configuration{DryRun: true}, c)

	err := p.ApplyChanges(context.Background(), &plan.Changes{
		Create: []*endpoint.Endpoint{ep("n.a.se", "A", 300, "192.0.2.1")},
		Delete: []*endpoint.Endpoint{
			ep("www.a.se", "A", 300, "192.0.2.1"),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if w := writes(c); len(w) != 0 {
		t.Fatalf("calls = %q", w)
	}
}

func TestApplyChangesUpdateMergedRecord(t *testing.T) {
	c := zoneA()
	c.add("za", api.Record{
		ID: "r1", Type: "A", Name: "www.a.se",
		Value: "192.0.2.1", TTL: 300,
	})
	p, _, _, _ := newTestProvider(hostup.Configuration{}, c)
	if _, err := p.Records(context.Background()); err != nil {
		t.Fatal(err)
	}
	// Made outside the webhook after Records: the rewrite of r1 into
	// 192.0.2.2 merges into it.
	c.add("za", api.Record{
		ID: "r9", Type: "A", Name: "www.a.se",
		Value: "192.0.2.2", TTL: 300,
	})

	err := p.ApplyChanges(context.Background(), &plan.Changes{
		UpdateNew: []*endpoint.Endpoint{
			ep("www.a.se", "A", 300, "192.0.2.2"),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(c.records["za"]) != 1 || c.records["za"][0].ID != "r9" {
		t.Fatalf("records = %+v", c.records["za"])
	}
}

func TestApplyChangesSnapshot(t *testing.T) {
	c := zoneA()
	p, _, clock, _ := newTestProvider(hostup.Configuration{}, c)
	changes := func() *plan.Changes {
		return &plan.Changes{Create: []*endpoint.Endpoint{
			ep("n.a.se", "A", 300, "192.0.2.1"),
		}}
	}
	countReads := func() int {
		n := 0
		for _, call := range c.calls {
			if call == "ListRecords za" {
				n++
			}
		}
		return n
	}

	// Records right before ApplyChanges: the records are reused.
	if _, err := p.Records(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := p.ApplyChanges(context.Background(), changes()); err != nil {
		t.Fatal(err)
	}
	if n := countReads(); n != 1 {
		t.Fatalf("record reads = %d, want 1", n)
	}
	if p.snap != nil {
		t.Fatal("snapshot kept after apply")
	}

	// No snapshot: ApplyChanges reads the records itself.
	if err := p.ApplyChanges(context.Background(), changes()); err != nil {
		t.Fatal(err)
	}
	if n := countReads(); n != 2 {
		t.Fatalf("record reads = %d, want 2", n)
	}

	// A stale snapshot is not used.
	if _, err := p.Records(context.Background()); err != nil {
		t.Fatal(err)
	}
	clock.advance(snapshotTTL + time.Second)
	if err := p.ApplyChanges(context.Background(), changes()); err != nil {
		t.Fatal(err)
	}
	if n := countReads(); n != 4 {
		t.Fatalf("record reads = %d, want 4", n)
	}

	// A failed read fails the apply.
	c.errs["ListRecords za"] = errors.New("boom")
	if err := p.ApplyChanges(context.Background(),
		changes()); err == nil {
		t.Fatal("expected an error")
	}
}

func TestApplyChangesNoChanges(t *testing.T) {
	c := zoneA()
	p, _, _, _ := newTestProvider(hostup.Configuration{}, c)
	if err := p.ApplyChanges(context.Background(),
		&plan.Changes{}); err != nil {
		t.Fatal(err)
	}
	if len(c.calls) != 0 {
		t.Fatalf("calls = %q", c.calls)
	}
}

func TestRoundTrip(t *testing.T) {
	// What is written reads back as the same endpoint, so the next plan
	// has nothing to do.
	desired := []*endpoint.Endpoint{
		ep("a.se", "CNAME", 300, "lb.example.net."),
		ep("www.a.se", "A", 300, "192.0.2.1", "192.0.2.2"),
		ep("a.se", "MX", 300, "10 mx1.a.se", "20 mx2.a.se."),
		ep("_sip._tcp.a.se", "SRV", 300, "1 2 5060 sip.a.se."),
		ep("t.a.se", "TXT", 300, `"heritage=external-dns,x=y"`),
		ep("m.a.se", "TXT", 300, `"v=DKIM1; p=abc" "def"`),
		ep("*.a.se", "A", 300, "192.0.2.9"),
		ep("idn.a.se", "CNAME", 300, "ö.example.com."),
		ep("sub.a.se", "NS", 300, "ns1.example.net."),
		ep("ö.a.se", "AAAA", 300, "2001:db8::1"),
		ep("_443._tcp.a.se", "TLSA", 300,
			"3 1 1 "+strings.ToUpper(sha256)),
		aliasEp("x.a.se", 300, "lb.example.net."),
	}
	c := zoneA()
	p, _, _, _ := newTestProvider(hostup.Configuration{}, c)
	adjusted, err := p.AdjustEndpoints(desired)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.ApplyChanges(context.Background(),
		&plan.Changes{Create: adjusted}); err != nil {
		t.Fatal(err)
	}
	// The fake stores names and values as given; HostUp answers in
	// Unicode.
	for i, r := range c.records["za"] {
		if r.Name == "xn--nda.a.se" {
			c.records["za"][i].Name = "ö.a.se"
		}
		if r.Value == "xn--nda.example.com" {
			c.records["za"][i].Value = "ö.example.com"
		}
	}
	got, err := p.Records(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if g, w := epStrings(got), epStrings(adjusted); !slices.Equal(g, w) {
		t.Fatalf("read back:\n got %q\nwant %q", g, w)
	}
}
