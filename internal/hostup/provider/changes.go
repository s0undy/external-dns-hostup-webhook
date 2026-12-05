// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 s0undy

package provider

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"

	"git.josefssonit.se/s0undy/external-dns-hostup-webhook/internal/hostup/api"
	"sigs.k8s.io/external-dns/endpoint"
	"sigs.k8s.io/external-dns/plan"
)

type opKind int

const (
	opDelete opKind = iota
	opCreate
	opUpdate
)

func (k opKind) String() string {
	return [...]string{"delete", "create", "update"}[k]
}

// operation is one HostUp API call. For a delete, input only describes
// the record for the log.
type operation struct {
	kind     opKind
	zone     zone
	recordID string
	input    api.RecordInput
}

func deleteOp(z zone, r api.Record) operation {
	return operation{
		kind: opDelete, zone: z, recordID: r.ID,
		input: api.RecordInput{Type: r.Type, Name: r.Name, Value: r.Value},
	}
}

func (o operation) logArgs() []any {
	args := []any{"zone", o.zone.name}
	if o.recordID != "" {
		args = append(args, "id", o.recordID)
	}
	args = append(args, "type", o.input.Type, "name", o.input.Name,
		"value", o.input.Value)
	if o.kind != opDelete {
		args = append(args, "ttl", o.input.TTL)
		if o.input.Priority != nil {
			args = append(args, "priority", *o.input.Priority)
		}
	}
	return args
}

// workset is the records of the zones being changed. Planned deletes are
// removed from it so that later steps see the result.
type workset map[string][]api.Record

// ApplyChanges applies the changes in the order deletes, creates, updates
// and stops at the first error. All changes are converted before any is
// applied, so a change that cannot be converted applies nothing.
func (p *HostUpProvider) ApplyChanges(
	ctx context.Context, changes *plan.Changes,
) error {
	if !changes.HasChanges() {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	// Whatever happens, the next call reads the records again.
	defer func() { p.snap = nil }()

	snap := p.snap
	if snap == nil || p.now().Sub(snap.at) > snapshotTTL {
		var err error
		if snap, err = p.readSnapshot(ctx); err != nil {
			return err
		}
	}
	ops, err := planOperations(snap, changes)
	if err != nil {
		return err
	}
	return p.execute(ctx, ops)
}

func planOperations(
	snap *snapshot, changes *plan.Changes,
) ([]operation, error) {
	ws := workset{}
	for id, recs := range snap.records {
		ws[id] = append([]api.Record(nil), recs...)
	}
	var ops []operation
	for _, step := range []struct {
		eps  []*endpoint.Endpoint
		plan func(zone, *endpoint.Endpoint, workset) ([]operation, error)
	}{
		{changes.Delete, planDelete},
		{changes.Create, planCreate},
		{changes.UpdateNew, planUpdate},
	} {
		for _, ep := range step.eps {
			z, ok := findZone(snap.zones, ep.DNSName)
			if !ok {
				slog.Warn("skipping endpoint: no zone matches it",
					"name", ep.DNSName, "type", ep.RecordType)
				continue
			}
			if !supportedTypes[ep.RecordType] {
				return nil, fmt.Errorf("%s %s: record type not supported",
					ep.DNSName, ep.RecordType)
			}
			o, err := step.plan(z, ep, ws)
			if err != nil {
				return nil, fmt.Errorf("%s %s: %w", ep.DNSName,
					ep.RecordType, err)
			}
			ops = append(ops, o...)
		}
	}
	// Deletes, then creates, then updates, across all zones.
	var ordered []operation
	for _, k := range []opKind{opDelete, opCreate, opUpdate} {
		for _, o := range ops {
			if o.kind == k {
				ordered = append(ordered, o)
			}
		}
	}
	return ordered, nil
}

// findZone returns the zone with the longest name that contains name.
func findZone(zones []zone, name string) (zone, bool) {
	name = strings.ToLower(normalizeHost(name))
	var best zone
	found := false
	for _, z := range zones {
		if inZone(name, z.name) && len(z.name) > len(best.name) {
			best, found = z, true
		}
	}
	return best, found
}

// hostupType returns the type the endpoint is stored as: a CNAME is
// stored as ALIAS at the apex, where HostUp refuses CNAME, and when the
// endpoint has the alias property.
func hostupType(z zone, ep *endpoint.Endpoint) string {
	if ep.RecordType == endpoint.RecordTypeCNAME &&
		(strings.ToLower(ep.DNSName) == z.name || wantsAlias(ep)) {
		return typeALIAS
	}
	return ep.RecordType
}

// currentSet returns the records of the endpoint's name and type. For a
// CNAME endpoint that is both CNAME and ALIAS records, so that switching
// between the two rewrites the records instead of creating conflicting
// ones.
func currentSet(z zone, ep *endpoint.Endpoint, ws workset) []api.Record {
	name := strings.ToLower(ep.DNSName)
	var set []api.Record
	for _, r := range ws[z.id] {
		match := r.Type == ep.RecordType ||
			(ep.RecordType == endpoint.RecordTypeCNAME &&
				r.Type == typeALIAS)
		if match && strings.ToLower(toASCII(r.Name)) == name {
			set = append(set, r)
		}
	}
	return set
}

// target returns a current record's value in ExternalDNS form, or "" if
// it cannot be read; such a record never matches a desired target.
func target(ep *endpoint.Endpoint, r api.Record) string {
	t, err := recordTarget(ep.RecordType, r)
	if err != nil {
		return ""
	}
	return t
}

func planDelete(
	z zone, ep *endpoint.Endpoint, ws workset,
) ([]operation, error) {
	set := currentSet(z, ep, ws)
	if len(set) == 0 {
		slog.Warn("record to delete not found", "name", ep.DNSName,
			"type", ep.RecordType)
		return nil, nil
	}
	ops := make([]operation, 0, len(set))
	deleted := map[string]bool{}
	for _, r := range set {
		ops = append(ops, deleteOp(z, r))
		deleted[r.ID] = true
	}
	var kept []api.Record
	for _, r := range ws[z.id] {
		if !deleted[r.ID] {
			kept = append(kept, r)
		}
	}
	ws[z.id] = kept
	return ops, nil
}

func planCreate(
	z zone, ep *endpoint.Endpoint, ws workset,
) ([]operation, error) {
	set := currentSet(z, ep, ws)
	if len(set) > 0 {
		slog.Warn("planning a creation but records exist; "+
			"creating the missing values only", "name", ep.DNSName,
			"type", ep.RecordType)
	}
	have := map[string]bool{}
	for _, r := range set {
		have[target(ep, r)] = true
	}
	ttl := defaultTTL
	if ep.RecordTTL.IsConfigured() {
		ttl = int(ep.RecordTTL)
	}
	var ops []operation
	for _, t := range ep.Targets {
		t = adjustTarget(ep.RecordType, t)
		if have[t] {
			continue
		}
		in, err := recordInput(z, ep, t, ttl)
		if err != nil {
			return nil, err
		}
		ops = append(ops, operation{kind: opCreate, zone: z, input: in})
		have[t] = true
	}
	return ops, nil
}

// planUpdate turns the current records of a set into the desired ones:
// values that stay keep their record (updated if the TTL changes), each
// removed value is rewritten in place into an added value, and what is
// left over is deleted or created.
func planUpdate(
	z zone, ep *endpoint.Endpoint, ws workset,
) ([]operation, error) {
	set := currentSet(z, ep, ws)
	if len(set) == 0 {
		slog.Warn("planning an update but no records exist; "+
			"creating them", "name", ep.DNSName, "type", ep.RecordType)
	}

	ttl := 0
	if ep.RecordTTL.IsConfigured() {
		ttl = int(ep.RecordTTL)
	}
	// TTL for records that are created or rewritten without a TTL.
	fallbackTTL := defaultTTL
	for i, r := range set {
		if i == 0 || r.TTL < fallbackTTL {
			fallbackTTL = r.TTL
		}
	}
	if ttl == 0 {
		ttl = fallbackTTL
	}

	desired := map[string]bool{}
	var added []string
	for _, t := range ep.Targets {
		t = adjustTarget(ep.RecordType, t)
		if !desired[t] {
			desired[t] = true
			added = append(added, t)
		}
	}
	var ops []operation
	var removed []api.Record
	kept := map[string]bool{}
	for _, r := range set {
		t := target(ep, r)
		if !desired[t] || kept[t] {
			// Not wanted, or a duplicate of a kept value.
			removed = append(removed, r)
			continue
		}
		kept[t] = true
		// HostUp changes the type in place (CNAME and ALIAS).
		if r.TTL != ttl || r.Type != hostupType(z, ep) {
			in, err := recordInput(z, ep, t, ttl)
			if err != nil {
				return nil, err
			}
			ops = append(ops, operation{
				kind: opUpdate, zone: z,
				recordID: r.ID, input: in,
			})
		}
	}
	added = slices.DeleteFunc(added, func(t string) bool { return kept[t] })

	for len(removed) > 0 && len(added) > 0 {
		in, err := recordInput(z, ep, added[0], ttl)
		if err != nil {
			return nil, err
		}
		ops = append(ops, operation{
			kind: opUpdate, zone: z,
			recordID: removed[0].ID, input: in,
		})
		removed, added = removed[1:], added[1:]
	}
	for _, r := range removed {
		ops = append(ops, deleteOp(z, r))
	}
	for _, t := range added {
		in, err := recordInput(z, ep, t, ttl)
		if err != nil {
			return nil, err
		}
		ops = append(ops, operation{kind: opCreate, zone: z, input: in})
	}
	return ops, nil
}

// recordInput converts one adjusted target into a HostUp record body.
func recordInput(
	z zone, ep *endpoint.Endpoint, t string, ttl int,
) (api.RecordInput, error) {
	in := api.RecordInput{
		Type:  hostupType(z, ep),
		Name:  relativeName(strings.ToLower(ep.DNSName), z.name),
		Value: t,
		TTL:   ttl,
	}
	if badWildcard(ep.DNSName) {
		return in, fmt.Errorf("name %q: HostUp accepts \"*\" only as "+
			"the whole first label; for TXT registry records set "+
			"--txt-wildcard-replacement", ep.DNSName)
	}
	switch ep.RecordType {
	case endpoint.RecordTypeMX:
		f := strings.Fields(t)
		if len(f) != 2 {
			return in, fmt.Errorf("MX target %q is not "+
				"\"priority host\"", t)
		}
		prio, err := parseUint16(f[0])
		if err != nil {
			return in, fmt.Errorf("MX target %q: priority: %w", t, err)
		}
		in.Priority, in.Value = &prio, f[1]
	case endpoint.RecordTypeSRV:
		f := strings.Fields(t)
		if len(f) != 4 {
			return in, fmt.Errorf("SRV target %q is not "+
				"\"priority weight port target\"", t)
		}
		var nums [3]int
		for i := range nums {
			n, err := parseUint16(f[i])
			if err != nil {
				return in, fmt.Errorf("SRV target %q: %w", t, err)
			}
			nums[i] = n
		}
		in.Priority, in.Weight, in.Port = &nums[0], &nums[1], &nums[2]
		in.Value = f[3]
	case endpoint.RecordTypeTXT:
		if strings.Contains(t, `"`) {
			return in, fmt.Errorf("TXT value %q: HostUp refuses "+
				"embedded double quotes", t)
		}
	case endpoint.RecordTypeTLSA:
		if _, err := endpoint.NewTLSARecord(t); err != nil {
			return in, err
		}
	}
	return in, nil
}

// badWildcard reports whether name has a "*" anywhere but as its whole
// first label, which HostUp refuses.
func badWildcard(name string) bool {
	for i, l := range strings.Split(name, ".") {
		if strings.Contains(l, "*") && (i > 0 || l != "*") {
			return true
		}
	}
	return false
}

// parseUint16 parses a number in 0..65535.
func parseUint16(s string) (int, error) {
	n, err := strconv.ParseUint(s, 10, 16)
	if err != nil {
		return 0, err
	}
	return int(n), nil
}

func (p *HostUpProvider) execute(ctx context.Context, ops []operation) error {
	for _, o := range ops {
		slog.Info(o.kind.String()+" record", o.logArgs()...)
		if p.dryRun {
			continue
		}
		var err error
		switch o.kind {
		case opDelete:
			err = p.client.DeleteRecord(ctx, o.zone.id, o.recordID)
		case opCreate:
			_, err = p.client.CreateRecord(ctx, o.zone.id, o.input)
		case opUpdate:
			var r *api.Record
			r, err = p.client.UpdateRecord(ctx, o.zone.id, o.recordID,
				o.input)
			if err == nil && r.ID != o.recordID {
				slog.Info("update merged into an equal record",
					"zone", o.zone.name, "id", o.recordID,
					"now", r.ID)
			}
		}
		if err != nil {
			return fmt.Errorf("%s record in zone %s: %w", o.kind,
				o.zone.name, err)
		}
	}
	return nil
}
