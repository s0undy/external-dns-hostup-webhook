// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 s0undy

package provider

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"git.josefssonit.se/s0undy/external-dns-hostup-webhook/internal/hostup"
	"git.josefssonit.se/s0undy/external-dns-hostup-webhook/internal/hostup/api"
	"sigs.k8s.io/external-dns/endpoint"
	"sigs.k8s.io/external-dns/plan"
)

// liveLabel holds every test record but the apex ALIAS. It starts with
// _edns-probe, so scripts/api-probe/cleanup.sh removes leftovers.
const liveLabel = "_edns-probe-live"

// TestLiveRoundTrip writes endpoints of every supported type to a real
// zone through the provider, reads them back, updates them and deletes
// them. Each step must read back what AdjustEndpoints made of the desired
// endpoints, so that ExternalDNS would plan no further changes. It needs
// HOSTUP_API_KEY and HOSTUP_TEST_ZONE, does not run with -short, and costs
// about 60 requests of the key's budget.
func TestLiveRoundTrip(t *testing.T) {
	if testing.Short() {
		t.Skip("live API test; runs without -short")
	}
	key := os.Getenv("HOSTUP_API_KEY")
	zoneName := strings.ToLower(normalizeHost(os.Getenv("HOSTUP_TEST_ZONE")))
	if key == "" || zoneName == "" {
		t.Skip("needs HOSTUP_API_KEY and HOSTUP_TEST_ZONE")
	}
	client, err := api.New(key,
		api.WithUserAgent("external-dns-hostup-webhook/live-test"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := hostup.Configuration{
		APIKey: key, BatchSize: hostup.MaxBatchSize, MaxFailCount: -1,
		DomainFilter: []string{zoneName},
	}
	p := New(&cfg, client, newFakeMetrics())
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	before := liveRecords(ctx, t, p)
	if _, ok := findZone(p.snap.zones, zoneName); !ok {
		t.Fatalf("zone %s not found with this key", zoneName)
	}
	// The apex ALIAS is tested only if the apex has none, so that the
	// test never deletes a record it did not make.
	apex := find(before, zoneName, endpoint.RecordTypeCNAME) == nil
	if !apex {
		t.Log("apex has a CNAME (ALIAS) already; skipping the apex test")
	}
	probes := func(eps []*endpoint.Endpoint) []*endpoint.Endpoint {
		var out []*endpoint.Endpoint
		for _, e := range eps {
			if strings.HasSuffix(e.DNSName, "."+liveLabel+"."+zoneName) ||
				(apex && e.DNSName == zoneName &&
					e.RecordType == endpoint.RecordTypeCNAME) {
				out = append(out, e)
			}
		}
		return out
	}
	deleteProbes := func(ctx context.Context) {
		left := probes(liveRecords(ctx, t, p))
		if len(left) == 0 {
			return
		}
		err := p.ApplyChanges(ctx, &plan.Changes{Delete: left})
		if err != nil {
			t.Errorf("deleting test records: %v", err)
		}
	}
	// Leftovers of an earlier run would turn creates into duplicates.
	deleteProbes(ctx)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(),
			2*time.Minute)
		defer cancel()
		deleteProbes(ctx)
		if left := probes(liveRecords(ctx, t, p)); len(left) > 0 {
			t.Errorf("test records left: %v", left)
		}
	})

	n := func(label string) string {
		return label + "." + liveLabel + "." + zoneName
	}
	tlsa := "3 1 1 0123456789ABCDEF0123456789ABCDEF " +
		"0123456789abcdef0123456789abcdef"
	desired := []*endpoint.Endpoint{
		ep(n("a"), "A", 300, "192.0.2.1", "192.0.2.2"),
		ep(n("aaaa"), "AAAA", 300, "2001:db8::1"),
		ep(n("cname"), "CNAME", 300, "target.example.net."),
		ep(n("idn-target"), "CNAME", 300, "ö.example.net"),
		aliasEp(n("alias"), 300, "lb.example.net"),
		ep(n("mx"), "MX", 300, "10 mail.example.net", "20 mx2.example.net"),
		ep(n("ns"), "NS", 300, "ns1.example.net"),
		ep("_sip._tcp."+n("srv"), "SRV", 300,
			"10 20 5060 sip.example.net"),
		ep(n("txt"), "TXT", 300, `"v=probe one" "two"`, "a=b; c\\d"),
		ep("_443._tcp."+n("tlsa"), "TLSA", 300, tlsa),
		ep(n("ö"), "A", 300, "192.0.2.3"),
		ep("*."+n("wild"), "A", 300, "192.0.2.4"),
	}
	if apex {
		desired = append(desired, ep(zoneName, "CNAME", 300,
			"lb.example.net"))
	}
	want := liveApply(ctx, t, p, &plan.Changes{Create: desired})
	got := probes(liveRecords(ctx, t, p))
	compareEndpoints(t, "after create", got, want)

	updated := []*endpoint.Endpoint{
		ep(n("a"), "A", 600, "192.0.2.1", "192.0.2.5"),
		ep(n("mx"), "MX", 300, "30 mail.example.net"),
		ep("_sip._tcp."+n("srv"), "SRV", 300,
			"10 30 5061 sip.example.net"),
		ep(n("txt"), "TXT", 300, "v=probe changed"),
	}
	var old []*endpoint.Endpoint
	for _, u := range updated {
		o := find(got, u.DNSName, u.RecordType)
		if o == nil {
			t.Fatalf("%s %s not read back", u.DNSName, u.RecordType)
		}
		old = append(old, o)
	}
	wantUpdated := liveApply(ctx, t, p, &plan.Changes{
		UpdateOld: old, UpdateNew: updated,
	})
	for _, u := range wantUpdated {
		for i, w := range want {
			if w.DNSName == u.DNSName && w.RecordType == u.RecordType {
				want[i] = u
			}
		}
	}
	got = probes(liveRecords(ctx, t, p))
	compareEndpoints(t, "after update", got, want)
}

// liveRecords reads the zone, failing the test on an error.
func liveRecords(
	ctx context.Context, t *testing.T, p *HostUpProvider,
) []*endpoint.Endpoint {
	t.Helper()
	eps, err := p.Records(ctx)
	if err != nil {
		t.Fatalf("Records: %v", err)
	}
	return eps
}

// liveApply adjusts the created and new endpoints of changes as
// ExternalDNS does, applies them, and returns the adjusted endpoints.
func liveApply(
	ctx context.Context, t *testing.T, p *HostUpProvider,
	changes *plan.Changes,
) []*endpoint.Endpoint {
	t.Helper()
	eps := changes.Create
	if len(eps) == 0 {
		eps = changes.UpdateNew
	}
	var adjusted []*endpoint.Endpoint
	for _, e := range eps {
		adjusted = append(adjusted, e.DeepCopy())
	}
	adjusted, err := p.AdjustEndpoints(adjusted)
	if err != nil {
		t.Fatalf("AdjustEndpoints: %v", err)
	}
	if len(changes.Create) > 0 {
		changes.Create = adjusted
	} else {
		changes.UpdateNew = adjusted
	}
	if err := p.ApplyChanges(ctx, changes); err != nil {
		t.Fatalf("ApplyChanges: %v", err)
	}
	return adjusted
}

func find(eps []*endpoint.Endpoint, name, typ string) *endpoint.Endpoint {
	for _, e := range eps {
		if e.DNSName == name && e.RecordType == typ {
			return e
		}
	}
	return nil
}

// compareEndpoints checks that got holds exactly the endpoints of want,
// compared as the ExternalDNS plan compares them.
func compareEndpoints(t *testing.T, step string, got,
	want []*endpoint.Endpoint,
) {
	t.Helper()
	for _, w := range want {
		g := find(got, w.DNSName, w.RecordType)
		switch {
		case g == nil:
			t.Errorf("%s: %s %s missing", step, w.DNSName, w.RecordType)
		case !g.Targets.Same(w.Targets) || g.RecordTTL != w.RecordTTL ||
			g.GetAliasProperty() != w.GetAliasProperty():
			t.Errorf("%s: got %v (alias %q), want %v (alias %q)", step,
				g, g.GetAliasProperty(), w, w.GetAliasProperty())
		}
	}
	for _, g := range got {
		if find(want, g.DNSName, g.RecordType) == nil {
			t.Errorf("%s: unexpected %v", step, g)
		}
	}
}
