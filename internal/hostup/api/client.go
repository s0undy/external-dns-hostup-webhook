// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 s0undy

// Package api is a client for the HostUp DNS API v2.
package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

const (
	// DefaultBaseURL is the HostUp API v2 endpoint.
	DefaultBaseURL = "https://cloud.hostup.se/api/v2"

	// HostUp stops most requests after 30 seconds on its side.
	defaultTimeout = 35 * time.Second

	maxResponseBody = 10 << 20
	maxRetries      = 2
	// Waits longer than this are not worth holding an ExternalDNS
	// request open for; the error is returned instead.
	maxRetryWait = 30 * time.Second
)

// Actions passed to the Observer.
const (
	ActionGetZones     = "get_zones"
	ActionGetRecords   = "get_records"
	ActionCreateRecord = "create_record"
	ActionUpdateRecord = "update_record"
	ActionDeleteRecord = "delete_record"
)

// Observer is told about every HTTP request the client makes.
type Observer interface {
	ObserveRequest(action string, duration time.Duration, err error)
}

// Client talks to the HostUp API.
type Client struct {
	baseURL   string
	apiKey    string
	userAgent string
	http      *http.Client
	budget    *Budget
	observer  Observer
	backoff   time.Duration
}

// Option configures a Client.
type Option func(*Client)

// WithBaseURL overrides DefaultBaseURL.
func WithBaseURL(u string) Option {
	return func(c *Client) { c.baseURL = u }
}

// WithHTTPClient overrides the HTTP client.
func WithHTTPClient(h *http.Client) Option {
	return func(c *Client) { c.http = h }
}

// WithBudget overrides the default request budget.
func WithBudget(b *Budget) Option {
	return func(c *Client) { c.budget = b }
}

// WithObserver sets the request observer.
func WithObserver(o Observer) Option {
	return func(c *Client) { c.observer = o }
}

// WithUserAgent sets the User-Agent header.
func WithUserAgent(ua string) Option {
	return func(c *Client) { c.userAgent = ua }
}

// New returns a client authenticating with apiKey.
func New(apiKey string, opts ...Option) (*Client, error) {
	if apiKey == "" {
		return nil, errors.New("empty HostUp API key")
	}
	c := &Client{
		baseURL:   DefaultBaseURL,
		apiKey:    apiKey,
		userAgent: "external-dns-hostup-webhook",
		http:      &http.Client{Timeout: defaultTimeout},
		budget:    NewBudget(DefaultBudgetLimit, DefaultBudgetWindow),
		backoff:   time.Second,
	}
	for _, o := range opts {
		o(c)
	}
	return c, nil
}

// Budget returns the client's request budget.
func (c *Client) Budget() *Budget {
	return c.budget
}

// ListZones returns every zone the API key can see, pageSize per request.
func (c *Client) ListZones(ctx context.Context, pageSize int) ([]Zone, error) {
	var zones []Zone
	q := url.Values{"limit": {strconv.Itoa(pageSize)}}
	for {
		var page zonePage
		err := c.do(ctx, ActionGetZones, http.MethodGet, "/dns-zones", q,
			nil, &page)
		if err != nil {
			return nil, err
		}
		zones = append(zones, page.Data...)
		if !page.HasMore || page.NextCursor == nil {
			return zones, nil
		}
		q.Set("cursor", *page.NextCursor)
	}
}

// ListRecords returns every record of a zone, SOA included.
func (c *Client) ListRecords(
	ctx context.Context, zoneID string,
) (*ZoneRecords, error) {
	var zr ZoneRecords
	err := c.do(ctx, ActionGetRecords, http.MethodGet,
		zonePath(zoneID)+"/records", nil, nil, &zr)
	if err != nil {
		return nil, err
	}
	return &zr, nil
}

// CreateRecord creates one record. Creating a record equal to an existing
// one returns the existing record.
func (c *Client) CreateRecord(
	ctx context.Context, zoneID string, in RecordInput,
) (*Record, error) {
	var r Record
	err := c.do(ctx, ActionCreateRecord, http.MethodPost,
		zonePath(zoneID)+"/records", nil, in, &r)
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// UpdateRecord replaces a record. If the result equals another record, the
// API deletes this one and returns the other, with a different ID.
func (c *Client) UpdateRecord(
	ctx context.Context, zoneID, recordID string, in RecordInput,
) (*Record, error) {
	var r Record
	err := c.do(ctx, ActionUpdateRecord, http.MethodPut,
		recordPath(zoneID, recordID), nil, in, &r)
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// DeleteRecord deletes a record. The API reports success for unknown IDs.
func (c *Client) DeleteRecord(
	ctx context.Context, zoneID, recordID string,
) error {
	return c.do(ctx, ActionDeleteRecord, http.MethodDelete,
		recordPath(zoneID, recordID), nil, nil, nil)
}

func zonePath(zoneID string) string {
	return "/dns-zones/" + url.PathEscape(zoneID)
}

func recordPath(zoneID, recordID string) string {
	return zonePath(zoneID) + "/records/" + url.PathEscape(recordID)
}

// do sends a request. Only GET requests are retried: a change that failed
// may still have been applied. A GET answered as if the key's budget were
// used up pauses all requests for a window: retrying would only extend
// HostUp's block.
func (c *Client) do(
	ctx context.Context, action, method, path string, query url.Values,
	in, out any,
) error {
	var body []byte
	if in != nil {
		var err error
		if body, err = json.Marshal(in); err != nil {
			return fmt.Errorf("encoding request: %w", err)
		}
	}
	attempts := 1
	if method == http.MethodGet {
		attempts += maxRetries
	}
	for attempt := 1; ; attempt++ {
		retryAfter, err := c.once(ctx, action, method, path, query, body,
			out)
		if method == http.MethodGet && keyBlocked(err) {
			until := c.budget.Exhaust()
			slog.Warn("HostUp answered 500 internal_error, as it does "+
				"when the key's request budget is used up; pausing "+
				"requests", "action", action, "until", until)
			return err
		}
		if err == nil || attempt >= attempts || !retryable(err) {
			return err
		}
		wait := max(c.backoff<<(attempt-1), retryAfter)
		if wait > maxRetryWait {
			return err
		}
		slog.Debug("retrying HostUp request", "action", action,
			"attempt", attempt+1, "wait", wait, "error", err)
		select {
		case <-ctx.Done():
			return errors.Join(err, ctx.Err())
		case <-time.After(wait):
		}
	}
}

func retryable(err error) bool {
	if errors.Is(err, ErrBudgetExhausted) || errors.Is(err, context.Canceled) ||
		errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var apiErr *Error
	if errors.As(err, &apiErr) {
		return apiErr.Status == http.StatusTooManyRequests ||
			apiErr.Status >= http.StatusInternalServerError
	}
	// Transport errors.
	return true
}

// keyBlocked tells whether err is HostUp's answer to a key whose budget is
// used up. A real server error looks the same.
func keyBlocked(err error) bool {
	var apiErr *Error
	return errors.As(err, &apiErr) &&
		apiErr.Status == http.StatusInternalServerError &&
		apiErr.Code == "internal_error"
}

// once sends one request and returns the server's Retry-After, if any.
func (c *Client) once(
	ctx context.Context, action, method, path string, query url.Values,
	body []byte, out any,
) (time.Duration, error) {
	if err := c.budget.Take(); err != nil {
		return 0, err
	}
	u := c.baseURL + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, reader)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", c.userAgent)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	start := time.Now()
	retryAfter, err := c.send(req, out)
	elapsed := time.Since(start)
	if c.observer != nil {
		c.observer.ObserveRequest(action, elapsed, err)
	}
	slog.Debug("HostUp request", "action", action, "method", method,
		"path", path, "duration", elapsed, "error", err)
	return retryAfter, err
}

func (c *Client) send(req *http.Request, out any) (time.Duration, error) {
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBody))
	if err != nil {
		return 0, fmt.Errorf("reading response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return parseRetryAfter(resp.Header.Get("Retry-After")),
			parseError(resp.StatusCode, data)
	}
	if out == nil || len(data) == 0 {
		return 0, nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return 0, fmt.Errorf("decoding response: %w", err)
	}
	return 0, nil
}

func parseRetryAfter(v string) time.Duration {
	secs, err := strconv.Atoi(v)
	if err != nil || secs < 0 {
		return 0
	}
	return time.Duration(secs) * time.Second
}
