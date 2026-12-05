// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 s0undy

package provider

import (
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"

	"git.josefssonit.se/s0undy/external-dns-hostup-webhook/internal/hostup/api"
	"golang.org/x/net/idna"
	"sigs.k8s.io/external-dns/endpoint"
)

const (
	apexName = "@"

	// TTL range HostUp accepts, and its default.
	minTTL     = 60
	maxTTL     = 86400
	defaultTTL = 3600

	typeALIAS = "ALIAS"
)

// supportedTypes are the record types the webhook manages.
var supportedTypes = map[string]bool{
	endpoint.RecordTypeA:     true,
	endpoint.RecordTypeAAAA:  true,
	endpoint.RecordTypeCNAME: true,
	endpoint.RecordTypeMX:    true,
	endpoint.RecordTypeNS:    true,
	endpoint.RecordTypeSRV:   true,
	endpoint.RecordTypeTXT:   true,
	endpoint.RecordTypeTLSA:  true,
}

var (
	// txtStrings matches a TXT value made of quoted strings only.
	txtStrings = regexp.MustCompile(`^"[^"]*"(?:\s*"[^"]*")*$`)
	txtString  = regexp.MustCompile(`"([^"]*)"`)
)

// toASCII converts the non-ASCII labels of a name to punycode. HostUp
// answers with Unicode names; ExternalDNS works with punycode.
func toASCII(name string) string {
	labels := strings.Split(name, ".")
	for i, l := range labels {
		if isASCII(l) {
			continue
		}
		a, err := idna.ToASCII(l)
		if err != nil {
			slog.Warn("cannot convert label to punycode", "label", l,
				"name", name, "error", err)
			continue
		}
		labels[i] = a
	}
	return strings.Join(labels, ".")
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// normalizeHost removes the trailing dot, which HostUp strips, and
// converts the host to punycode.
func normalizeHost(h string) string {
	return toASCII(strings.TrimSuffix(h, "."))
}

// relativeName returns name relative to zone, "@" for the apex.
func relativeName(name, zone string) string {
	if name == zone {
		return apexName
	}
	return strings.TrimSuffix(name, "."+zone)
}

// inZone reports whether name is zone or a name below it.
func inZone(name, zone string) bool {
	return name == zone || strings.HasSuffix(name, "."+zone)
}

type setKey struct {
	name string
	typ  string
}

// recordsToEndpoints groups a zone's records into one endpoint per name
// and type. It returns the endpoints and the number of records skipped.
func recordsToEndpoints(
	zone string, records []api.Record,
) ([]*endpoint.Endpoint, int) {
	sets := map[setKey]*endpoint.Endpoint{}
	var eps []*endpoint.Endpoint
	skipped := 0
	for _, r := range records {
		name := strings.ToLower(toASCII(r.Name))
		typ := r.Type
		// ALIAS is reported as CNAME, outside the apex with the alias
		// property; see hostupType.
		alias := false
		if typ == typeALIAS {
			typ = endpoint.RecordTypeCNAME
			alias = name != zone
		}
		if !supportedTypes[typ] ||
			(typ == endpoint.RecordTypeNS && name == zone) {
			skipped++
			continue
		}
		target, err := recordTarget(typ, r)
		if err != nil {
			slog.Warn("skipping record", "zone", zone, "name", name,
				"type", r.Type, "id", r.ID, "error", err)
			skipped++
			continue
		}
		k := setKey{name, typ}
		ep, ok := sets[k]
		if !ok {
			ep = endpoint.NewEndpointWithTTL(name, typ,
				endpoint.TTL(r.TTL))
			if ep == nil {
				// Logged by ExternalDNS: a label is too long.
				skipped++
				continue
			}
			if alias {
				ep.WithAliasProperty(endpoint.AliasTrue)
			}
			sets[k] = ep
			eps = append(eps, ep)
		} else if endpoint.TTL(r.TTL) < ep.RecordTTL {
			// Mixed TTLs: report the lowest; the next update of the
			// set aligns them.
			ep.RecordTTL = endpoint.TTL(r.TTL)
		}
		ep.Targets = append(ep.Targets, target)
	}
	return eps, skipped
}

// recordTarget returns a record's value in ExternalDNS target format.
func recordTarget(typ string, r api.Record) (string, error) {
	switch typ {
	case endpoint.RecordTypeMX:
		if r.Priority == nil {
			return "", errors.New("MX record without priority")
		}
		return fmt.Sprintf("%d %s", *r.Priority, normalizeHost(r.Value)),
			nil
	case endpoint.RecordTypeSRV:
		return srvTarget(r)
	case endpoint.RecordTypeCNAME, endpoint.RecordTypeNS:
		return normalizeHost(r.Value), nil
	case endpoint.RecordTypeTLSA:
		t, err := endpoint.NewTLSARecord(r.Value)
		if err != nil {
			return "", err
		}
		return t.String(), nil
	}
	return r.Value, nil
}

// srvTarget builds "priority weight port target". HostUp returns weight
// and port inside the value; the documented separate fields are accepted
// too.
func srvTarget(r api.Record) (string, error) {
	if r.Priority == nil {
		return "", errors.New("SRV record without priority")
	}
	f := strings.Fields(r.Value)
	switch {
	case len(f) == 3:
		return fmt.Sprintf("%d %s %s %s", *r.Priority, f[0], f[1],
			normalizeHost(f[2])), nil
	case len(f) == 1 && r.Weight != nil && r.Port != nil:
		return fmt.Sprintf("%d %d %d %s", *r.Priority, *r.Weight, *r.Port,
			normalizeHost(f[0])), nil
	}
	return "", fmt.Errorf("unexpected SRV value %q", r.Value)
}

// adjustTarget brings a desired target into the form recordTarget
// returns, so that the plan compares like with like.
func adjustTarget(typ, target string) string {
	switch typ {
	case endpoint.RecordTypeCNAME, endpoint.RecordTypeNS:
		return normalizeHost(target)
	case endpoint.RecordTypeMX:
		prio, host, ok := strings.Cut(target, " ")
		if !ok {
			return target
		}
		return prio + " " + normalizeHost(strings.TrimSpace(host))
	case endpoint.RecordTypeSRV:
		f := strings.Fields(target)
		if len(f) != 4 {
			return target
		}
		f[3] = normalizeHost(f[3])
		return strings.Join(f, " ")
	case endpoint.RecordTypeTLSA:
		// HostUp stores the hex in lower case and in one piece.
		if t, err := endpoint.NewTLSARecord(target); err == nil {
			return t.String()
		}
	case endpoint.RecordTypeTXT:
		// HostUp stores "abc" as abc and "a b" "c" as a bc.
		if txtStrings.MatchString(target) {
			var b strings.Builder
			for _, m := range txtString.FindAllStringSubmatch(target, -1) {
				b.WriteString(m[1])
			}
			return b.String()
		}
	}
	return target
}

// wantsAlias reports whether a CNAME endpoint asks for an ALIAS record.
func wantsAlias(ep *endpoint.Endpoint) bool {
	return ep.GetAliasProperty() == endpoint.AliasTrue
}

// adjustAlias keeps the alias property of a CNAME endpoint only where
// Records reports it: set to "true" on a name that is not a zone apex.
// An apex CNAME is stored as ALIAS anyway and read back without it.
func adjustAlias(ep *endpoint.Endpoint, zones []zone) {
	z, ok := findZone(zones, ep.DNSName)
	if !wantsAlias(ep) || (ok && z.name == ep.DNSName) {
		ep.DeleteProviderSpecificProperty(endpoint.ProviderSpecificAlias)
	}
}

// clampTTL keeps a configured TTL inside the range HostUp accepts.
func clampTTL(ttl endpoint.TTL) endpoint.TTL {
	if !ttl.IsConfigured() {
		return ttl
	}
	return max(min(ttl, maxTTL), minTTL)
}
