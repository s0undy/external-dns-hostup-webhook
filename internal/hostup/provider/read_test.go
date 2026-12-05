// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 s0undy

package provider

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"git.josefssonit.se/s0undy/external-dns-hostup-webhook/internal/hostup"
	"git.josefssonit.se/s0undy/external-dns-hostup-webhook/internal/hostup/api"
	"sigs.k8s.io/external-dns/endpoint"
)

// epString is a compact, comparable form of an endpoint.
func epString(ep *endpoint.Endpoint) string {
	t := slices.Clone([]string(ep.Targets))
	slices.Sort(t)
	s := ep.DNSName + " " + ep.RecordType + " " +
		strconv.FormatInt(int64(ep.RecordTTL), 10) + " " +
		endpoint.Targets(t).String()
	for _, ps := range ep.ProviderSpecific {
		s += " " + ps.Name + "=" + ps.Value
	}
	return s
}

func epStrings(eps []*endpoint.Endpoint) []string {
	out := make([]string, len(eps))
	for i, ep := range eps {
		out[i] = epString(ep)
	}
	slices.Sort(out)
	return out
}

// sha256 is TLSA certificate data of the length matching type 1 needs.
const sha256 = "0123456789abcdef0123456789abcdef" +
	"0123456789abcdef0123456789abcdef"

func TestRecordsToEndpoints(t *testing.T) {
	recs := []api.Record{
		{
			Type: "SOA", Name: "a.se", Value: "dns1.hostup.se x 1 2 3 4 5",
			TTL: 7200,
		},
		{Type: "NS", Name: "a.se", Value: "dns1.hostup.se", TTL: 3600},
		{Type: "A", Name: "a.se", Value: "192.0.2.1", TTL: 300},
		{Type: "A", Name: "www.a.se", Value: "192.0.2.1", TTL: 600},
		{Type: "A", Name: "www.a.se", Value: "192.0.2.2", TTL: 300},
		{Type: "AAAA", Name: "www.a.se", Value: "2001:db8::1", TTL: 300},
		{Type: "ALIAS", Name: "a.se", Value: "lb.example.net", TTL: 300},
		{
			Type: "ALIAS", Name: "sub.a.se", Value: "lb.example.net",
			TTL: 300,
		},
		{
			Type: "CNAME", Name: "c.a.se", Value: "target.example.com",
			TTL: 300,
		},
		{
			Type: "MX", Name: "a.se", Value: "mx1.a.se", TTL: 300,
			Priority: intp(10),
		},
		{
			Type: "MX", Name: "a.se", Value: "mx2.a.se", TTL: 300,
			Priority: intp(20),
		},
		{Type: "MX", Name: "bad.a.se", Value: "mx1.a.se", TTL: 300},
		{
			Type: "SRV", Name: "_sip._tcp.a.se", Value: "5 5060 sip.a.se",
			TTL: 300, Priority: intp(10),
		},
		{
			Type: "SRV", Name: "_xmpp._tcp.a.se", Value: "xmpp.a.se",
			TTL: 300, Priority: intp(1), Weight: intp(2), Port: intp(3),
		},
		{
			Type: "SRV", Name: "_bad._tcp.a.se", Value: "1 2", TTL: 300,
			Priority: intp(1),
		},
		{
			Type: "SRV", Name: "_nop._tcp.a.se", Value: "1 2 x.a.se",
			TTL: 300,
		},
		{Type: "NS", Name: "sub.a.se", Value: "ns1.example.net", TTL: 300},
		{
			Type: "TXT", Name: "_dmarc.a.se", Value: "v=DMARC1; p=none",
			TTL: 300,
		},
		{Type: "CAA", Name: "a.se", Value: `0 issue "x"`, TTL: 300},
		{
			Type: "TLSA", Name: "_443._tcp.a.se", Value: "3 1 1 " + sha256,
			TTL: 300,
		},
		{
			Type: "TLSA", Name: "_444._tcp.a.se", Value: "3 1 1 ab",
			TTL: 300,
		},
		{Type: "A", Name: "ö.a.se", Value: "192.0.2.3", TTL: 300},
		{Type: "A", Name: "UPPER.a.se", Value: "192.0.2.4", TTL: 300},
		{Type: "A", Name: "*.a.se", Value: "192.0.2.5", TTL: 300},
		{
			Type: "CNAME", Name: "idn.a.se", Value: "ö.example.com",
			TTL: 300,
		},
	}
	eps, skipped := recordsToEndpoints("a.se", recs)
	want := []string{
		"*.a.se A 300 192.0.2.5",
		"_443._tcp.a.se TLSA 300 3 1 1 " + sha256,
		"_dmarc.a.se TXT 300 v=DMARC1; p=none",
		"_sip._tcp.a.se SRV 300 10 5 5060 sip.a.se",
		"_xmpp._tcp.a.se SRV 300 1 2 3 xmpp.a.se",
		"a.se A 300 192.0.2.1",
		"a.se CNAME 300 lb.example.net",
		"a.se MX 300 10 mx1.a.se;20 mx2.a.se",
		"c.a.se CNAME 300 target.example.com",
		"idn.a.se CNAME 300 xn--nda.example.com",
		"sub.a.se CNAME 300 lb.example.net alias=true",
		"sub.a.se NS 300 ns1.example.net",
		"upper.a.se A 300 192.0.2.4",
		"www.a.se A 300 192.0.2.1;192.0.2.2",
		"www.a.se AAAA 300 2001:db8::1",
		"xn--nda.a.se A 300 192.0.2.3",
	}
	got := epStrings(eps)
	if !slices.Equal(got, want) {
		t.Fatalf("endpoints:\n got %q\nwant %q", got, want)
	}
	// SOA, apex NS, MX without priority, two bad SRV, CAA, bad TLSA.
	if skipped != 7 {
		t.Fatalf("skipped = %d, want 7", skipped)
	}
}

func TestAdjustEndpoints(t *testing.T) {
	p, _, _, _ := newTestProvider(hostup.Configuration{}, newFakeClient())
	in := []*endpoint.Endpoint{
		endpoint.NewEndpointWithTTL("WWW.a.se.", "A", 30, "192.0.2.1"),
		endpoint.NewEndpointWithTTL("x.a.se", "A", 100000, "192.0.2.1"),
		endpoint.NewEndpoint("y.a.se", "A", "192.0.2.1"),
		endpoint.NewEndpointWithTTL("c.a.se", "CNAME", 300,
			"Target.ö.example."),
		endpoint.NewEndpointWithTTL("a.se", "MX", 300, "10 mx.a.se."),
		endpoint.NewEndpointWithTTL("ns.a.se", "NS", 300, "ns1.x.net."),
		endpoint.NewEndpointWithTTL("_s._tcp.a.se", "SRV", 300,
			"1 2 3 sip.a.se."),
		endpoint.NewEndpointWithTTL("t.a.se", "TXT", 300,
			`"heritage=external-dns"`, `plain`, `"`),
		endpoint.NewEndpointWithTTL("m.a.se", "TXT", 300,
			`"one" "two"`, `"a b"  "c"`, `"x""y"`, `"p" q "r"`),
		endpoint.NewEndpointWithTTL("ö.a.se", "A", 300, "192.0.2.1"),
		endpoint.NewEndpointWithTTL("_443._tcp.a.se", "TLSA", 300,
			"3 1 1 "+strings.ToUpper(sha256[:32])+" "+sha256[32:],
			"3 1 1 xyz"),
	}
	out, err := p.AdjustEndpoints(in)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"_443._tcp.a.se TLSA 300 3 1 1 " + sha256 + ";3 1 1 xyz",
		"_s._tcp.a.se SRV 300 1 2 3 sip.a.se",
		"a.se MX 300 10 mx.a.se",
		"c.a.se CNAME 300 Target.xn--nda.example",
		`m.a.se TXT 300 "p" q "r";a bc;onetwo;xy`,
		"ns.a.se NS 300 ns1.x.net",
		`t.a.se TXT 300 ";heritage=external-dns;plain`,
		"www.a.se A 60 192.0.2.1",
		"x.a.se A 86400 192.0.2.1",
		"xn--nda.a.se A 300 192.0.2.1",
		"y.a.se A 0 192.0.2.1",
	}
	if got := epStrings(out); !slices.Equal(got, want) {
		t.Fatalf("endpoints:\n got %q\nwant %q", got, want)
	}
}

func TestAdjustEndpointsAlias(t *testing.T) {
	c := newFakeClient(
		api.Zone{ID: "za", Name: "a.se"},
		api.Zone{ID: "zs", Name: "sub.a.se"},
	)
	p, _, _, _ := newTestProvider(hostup.Configuration{}, c)
	alias := func(name, value string) *endpoint.Endpoint {
		return endpoint.NewEndpointWithTTL(name, "CNAME", 300,
			"lb.example.net").WithProviderSpecific("alias", value)
	}
	in := func() []*endpoint.Endpoint {
		return []*endpoint.Endpoint{
			alias("x.a.se", "true"),
			alias("y.a.se", "false"),
			alias("a.se", "true"),
			alias("sub.a.se", "true"),
			endpoint.NewEndpointWithTTL("z.a.se", "A", 300,
				"192.0.2.1").WithProviderSpecific("alias", "true"),
		}
	}

	// Without records read, the apex is not known.
	out, err := p.AdjustEndpoints(in())
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"a.se CNAME 300 lb.example.net alias=true",
		"sub.a.se CNAME 300 lb.example.net alias=true",
		"x.a.se CNAME 300 lb.example.net alias=true",
		"y.a.se CNAME 300 lb.example.net",
		"z.a.se A 300 192.0.2.1 alias=true",
	}
	if got := epStrings(out); !slices.Equal(got, want) {
		t.Fatalf("endpoints:\n got %q\nwant %q", got, want)
	}

	// After Records, an apex CNAME loses the property: it is stored as
	// ALIAS anyway and read back without it.
	if _, err := p.Records(context.Background()); err != nil {
		t.Fatal(err)
	}
	if out, err = p.AdjustEndpoints(in()); err != nil {
		t.Fatal(err)
	}
	want = []string{
		"a.se CNAME 300 lb.example.net",
		"sub.a.se CNAME 300 lb.example.net",
		"x.a.se CNAME 300 lb.example.net alias=true",
		"y.a.se CNAME 300 lb.example.net",
		"z.a.se A 300 192.0.2.1 alias=true",
	}
	if got := epStrings(out); !slices.Equal(got, want) {
		t.Fatalf("endpoints:\n got %q\nwant %q", got, want)
	}
}

func TestAdjustTargetMalformed(t *testing.T) {
	for _, tt := range []struct{ typ, in string }{
		{"MX", "mx.a.se"},
		{"SRV", "1 2 sip.a.se"},
		{"TLSA", "3 1 1"},
	} {
		if got := adjustTarget(tt.typ, tt.in); got != tt.in {
			t.Errorf("adjustTarget(%s, %q) = %q", tt.typ, tt.in, got)
		}
	}
}

func TestToASCIIInvalidLabel(t *testing.T) {
	// A label idna rejects is left as it is.
	in := "\xff.a.se"
	if got := toASCII(in); got != in {
		t.Fatalf("toASCII(%q) = %q", in, got)
	}
}

func twoZoneClient() *fakeClient {
	c := newFakeClient(
		api.Zone{ID: "zone_a", Name: "a.se"},
		api.Zone{ID: "zone_b", Name: "b.se"},
		api.Zone{ID: "zone_ö", Name: "ö.se"},
	)
	c.add("zone_a", api.Record{Type: "SOA", Name: "a.se", Value: "x"})
	c.add("zone_a", api.Record{
		Type: "A", Name: "www.a.se",
		Value: "192.0.2.1", TTL: 300,
	})
	c.add("zone_b", api.Record{
		Type: "A", Name: "b.se",
		Value: "192.0.2.2", TTL: 300,
	})
	c.add("zone_ö", api.Record{
		Type: "A", Name: "www.ö.se",
		Value: "192.0.2.3", TTL: 300,
	})
	return c
}

func TestRecords(t *testing.T) {
	c := twoZoneClient()
	p, m, _, _ := newTestProvider(hostup.Configuration{
		DomainFilter: []string{"a.se", "xn--nda.se"},
	}, c)

	eps, err := p.Records(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"www.a.se A 300 192.0.2.1",
		"www.xn--nda.se A 300 192.0.2.3",
	}
	if got := epStrings(eps); !slices.Equal(got, want) {
		t.Fatalf("endpoints = %q, want %q", got, want)
	}
	if m.filteredOut != 1 {
		t.Errorf("filtered out = %d, want 1", m.filteredOut)
	}
	if m.skipped["a.se"] != 1 || m.skipped["xn--nda.se"] != 0 {
		t.Errorf("skipped = %v", m.skipped)
	}
	if m.zoneRecords["a.se"] != [2]int{2, 200} {
		t.Errorf("zone records = %v", m.zoneRecords)
	}
	wantCalls := []string{
		"ListZones", "ListRecords zone_a", "ListRecords zone_ö",
	}
	if !slices.Equal(c.calls, wantCalls) {
		t.Errorf("calls = %q, want %q", c.calls, wantCalls)
	}
	if p.snap == nil || len(p.snap.zones) != 2 {
		t.Errorf("snapshot = %+v", p.snap)
	}
}

func TestRecordsZoneCache(t *testing.T) {
	c := twoZoneClient()
	p, _, clock, _ := newTestProvider(hostup.Configuration{
		ZoneCacheTTL: 60,
	}, c)

	countZones := func() int {
		n := 0
		for _, call := range c.calls {
			if call == "ListZones" {
				n++
			}
		}
		return n
	}
	for range 2 {
		if _, err := p.Records(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if n := countZones(); n != 1 {
		t.Fatalf("ListZones calls = %d, want 1", n)
	}
	clock.advance(61 * time.Second)
	if _, err := p.Records(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := countZones(); n != 2 {
		t.Fatalf("ListZones calls = %d, want 2", n)
	}
}

func TestRecordsNoZoneCache(t *testing.T) {
	c := twoZoneClient()
	p, _, _, _ := newTestProvider(hostup.Configuration{}, c)
	for range 2 {
		if _, err := p.Records(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if c.calls[0] != "ListZones" || c.calls[4] != "ListZones" {
		t.Fatalf("calls = %q", c.calls)
	}
}

func TestRecordsFailCount(t *testing.T) {
	c := twoZoneClient()
	p, _, _, fatals := newTestProvider(hostup.Configuration{
		MaxFailCount: 2,
	}, c)
	boom := errors.New("boom")

	c.errs["ListZones"] = boom
	if _, err := p.Records(context.Background()); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	// A success resets the count.
	delete(c.errs, "ListZones")
	if _, err := p.Records(context.Background()); err != nil {
		t.Fatal(err)
	}
	if p.failCount != 0 {
		t.Fatalf("fail count = %d after a success", p.failCount)
	}
	// A failed record read counts too.
	c.errs["ListRecords zone_b"] = boom
	_, _ = p.Records(context.Background())
	if len(*fatals) != 0 {
		t.Fatalf("fatal after one failure: %q", *fatals)
	}
	_, _ = p.Records(context.Background())
	if len(*fatals) != 1 {
		t.Fatalf("fatals = %q, want one", *fatals)
	}
}

func TestRecordsFailCountDisabled(t *testing.T) {
	c := twoZoneClient()
	c.errs["ListZones"] = errors.New("boom")
	p, _, _, fatals := newTestProvider(hostup.Configuration{
		MaxFailCount: -1,
	}, c)
	for range 5 {
		_, _ = p.Records(context.Background())
	}
	if len(*fatals) != 0 || p.failCount != 0 {
		t.Fatalf("fatals = %q, count = %d", *fatals, p.failCount)
	}
}

func TestGetDomainFilter(t *testing.T) {
	p, _, _, _ := newTestProvider(hostup.Configuration{
		DomainFilter: []string{"a.se"},
	}, newFakeClient())
	df, ok := p.GetDomainFilter().(*endpoint.DomainFilter)
	if !ok || !df.Match("www.a.se") || df.Match("b.se") {
		t.Fatalf("domain filter = %+v", p.GetDomainFilter())
	}
}

func TestRecordsEmptyIsNotNil(t *testing.T) {
	// ExternalDNS gets [] rather than null for an empty zone.
	p, _, _, _ := newTestProvider(hostup.Configuration{},
		newFakeClient(api.Zone{ID: "za", Name: "a.se"}))
	eps, err := p.Records(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if eps == nil {
		t.Fatal("Records returned nil")
	}
}
