// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 s0undy

package api

// Zone is a DNS zone as listed by GET /dns-zones.
type Zone struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Status    string `json:"status"`
	Kind      string `json:"kind"`
	IsDNSOnly bool   `json:"isDnsOnly"`
}

// Record is a single DNS record. HostUp stores one record per value.
type Record struct {
	ID    string `json:"id"`
	Type  string `json:"type"`
	Name  string `json:"name"`
	Value string `json:"value"`
	TTL   int    `json:"ttl"`
	// Priority is set for MX and SRV records only.
	Priority *int `json:"priority"`
	// Weight and Port are documented for SRV, but the API returns them
	// inside Value ("weight port target") and leaves these null.
	Weight *int `json:"weight"`
	Port   *int `json:"port"`
}

// RecordInput is the body of a record create or update.
type RecordInput struct {
	Type     string `json:"type"`
	Name     string `json:"name"`
	Value    string `json:"value"`
	TTL      int    `json:"ttl"`
	Priority *int   `json:"priority,omitempty"`
	Weight   *int   `json:"weight,omitempty"`
	Port     *int   `json:"port,omitempty"`
}

// ZoneInfo is the zone summary returned with a record list.
type ZoneInfo struct {
	ID                     string `json:"id"`
	Name                   string `json:"name"`
	Status                 string `json:"status"`
	RecordCount            int    `json:"recordCount"`
	TotalRecordCount       int    `json:"totalRecordCount"`
	LiveRecordLimit        int    `json:"liveRecordLimit"`
	ExceedsLiveRecordLimit bool   `json:"exceedsLiveRecordLimit"`
}

// ZoneRecords is the response of GET /dns-zones/{id}/records.
type ZoneRecords struct {
	Zone    ZoneInfo `json:"zone"`
	Records []Record `json:"records"`
}

type zonePage struct {
	Data       []Zone  `json:"data"`
	HasMore    bool    `json:"hasMore"`
	NextCursor *string `json:"nextCursor"`
}
