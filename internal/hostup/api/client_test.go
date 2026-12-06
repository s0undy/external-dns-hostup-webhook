// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 s0undy

package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

type call struct {
	method      string
	path        string
	rawPath     string
	query       string
	auth        string
	contentType string
	body        string
}

// fakeAPI records calls and answers them with handler.
type fakeAPI struct {
	mu      sync.Mutex
	calls   []call
	handler func(w http.ResponseWriter, r *http.Request, n int)
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	f.calls = append(f.calls, call{
		method:      r.Method,
		path:        r.URL.Path,
		rawPath:     r.URL.EscapedPath(),
		query:       r.URL.RawQuery,
		auth:        r.Header.Get("Authorization"),
		contentType: r.Header.Get("Content-Type"),
		body:        string(body),
	})
	n := len(f.calls)
	f.mu.Unlock()
	f.handler(w, r, n)
}

type observed struct {
	action string
	err    error
}

type recordingObserver struct {
	mu   sync.Mutex
	seen []observed
}

func (o *recordingObserver) ObserveRequest(
	action string, _ time.Duration, err error,
) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.seen = append(o.seen, observed{action, err})
}

func newTestClient(
	t *testing.T, h func(http.ResponseWriter, *http.Request, int),
	opts ...Option,
) (*Client, *fakeAPI) {
	t.Helper()
	f := &fakeAPI{handler: h}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	opts = append([]Option{WithBaseURL(srv.URL)}, opts...)
	c, err := New("sk_test", opts...)
	if err != nil {
		t.Fatal(err)
	}
	c.backoff = time.Millisecond
	return c, f
}

func writeJSON(w http.ResponseWriter, status int, v string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, v)
}

func problem(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"status": status, "code": code, "detail": "failed",
	})
}

func intp(i int) *int { return &i }

func TestNewRequiresKey(t *testing.T) {
	if _, err := New(""); err == nil {
		t.Fatal("expected an error for an empty key")
	}
}

func TestListZonesPaging(t *testing.T) {
	c, f := newTestClient(t, func(w http.ResponseWriter, r *http.Request,
		n int,
	) {
		if n == 1 {
			writeJSON(w, 200, `{"data":[{"id":"zone_1","name":"a.se",`+
				`"status":"active","kind":"linked","isDnsOnly":false}],`+
				`"hasMore":true,"nextCursor":"c 1"}`)
			return
		}
		writeJSON(w, 200, `{"data":[{"id":"zone_2","name":"b.se"}],`+
			`"hasMore":false,"nextCursor":null}`)
	})

	zones, err := c.ListZones(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	want := []Zone{
		{ID: "zone_1", Name: "a.se", Status: "active", Kind: "linked"},
		{ID: "zone_2", Name: "b.se"},
	}
	if len(zones) != len(want) {
		t.Fatalf("zones = %+v", zones)
	}
	for i := range want {
		if zones[i] != want[i] {
			t.Fatalf("zone %d = %+v, want %+v", i, zones[i], want[i])
		}
	}
	if len(f.calls) != 2 {
		t.Fatalf("calls = %d, want 2", len(f.calls))
	}
	if q := f.calls[0].query; q != "limit=1" {
		t.Fatalf("first query = %q", q)
	}
	if q := f.calls[1].query; q != "cursor=c+1&limit=1" {
		t.Fatalf("second query = %q", q)
	}
	for _, cl := range f.calls {
		if cl.method != "GET" || cl.path != "/dns-zones" {
			t.Fatalf("call = %+v", cl)
		}
		if cl.auth != "Bearer sk_test" {
			t.Fatalf("auth = %q", cl.auth)
		}
	}
}

func TestListRecords(t *testing.T) {
	c, f := newTestClient(t, func(w http.ResponseWriter, _ *http.Request,
		_ int,
	) {
		writeJSON(w, 200, `{"zone":{"id":"zone_1","name":"a.se",`+
			`"status":"active","recordCount":1,"totalRecordCount":1,`+
			`"liveRecordLimit":200,"exceedsLiveRecordLimit":false},`+
			`"records":[{"id":"drr_1","type":"SRV",`+
			`"name":"_sip._tcp.a.se","value":"5 5060 sip.a.se",`+
			`"ttl":300,"priority":10,"weight":null,"port":null}]}`)
	})

	zr, err := c.ListRecords(context.Background(), "zone_1")
	if err != nil {
		t.Fatal(err)
	}
	if f.calls[0].path != "/dns-zones/zone_1/records" {
		t.Fatalf("path = %q", f.calls[0].path)
	}
	if zr.Zone.LiveRecordLimit != 200 || zr.Zone.Name != "a.se" {
		t.Fatalf("zone = %+v", zr.Zone)
	}
	r := zr.Records[0]
	if r.ID != "drr_1" || r.Value != "5 5060 sip.a.se" || r.TTL != 300 ||
		r.Priority == nil || *r.Priority != 10 || r.Weight != nil {
		t.Fatalf("record = %+v", r)
	}
}

func TestCreateRecord(t *testing.T) {
	c, f := newTestClient(t, func(w http.ResponseWriter, _ *http.Request,
		_ int,
	) {
		writeJSON(w, 201, `{"id":"drr_1","type":"MX","name":"a.se",`+
			`"value":"mx.a.se","ttl":300,"priority":10}`)
	})

	r, err := c.CreateRecord(context.Background(), "zone_1", RecordInput{
		Type: "MX", Name: "@", Value: "mx.a.se", TTL: 300,
		Priority: intp(10),
	})
	if err != nil {
		t.Fatal(err)
	}
	if r.ID != "drr_1" {
		t.Fatalf("record = %+v", r)
	}
	cl := f.calls[0]
	if cl.method != "POST" || cl.path != "/dns-zones/zone_1/records" ||
		cl.contentType != "application/json" {
		t.Fatalf("call = %+v", cl)
	}
	want := `{"type":"MX","name":"@","value":"mx.a.se","ttl":300,` +
		`"priority":10}`
	if cl.body != want {
		t.Fatalf("body = %s, want %s", cl.body, want)
	}
}

func TestUpdateRecord(t *testing.T) {
	c, f := newTestClient(t, func(w http.ResponseWriter, _ *http.Request,
		_ int,
	) {
		writeJSON(w, 200, `{"id":"drr_other","type":"A","name":"a.se",`+
			`"value":"192.0.2.1","ttl":60}`)
	})

	r, err := c.UpdateRecord(context.Background(), "zone_1", "drr/1",
		RecordInput{Type: "A", Name: "@", Value: "192.0.2.1", TTL: 60})
	if err != nil {
		t.Fatal(err)
	}
	if r.ID != "drr_other" {
		t.Fatalf("record = %+v", r)
	}
	cl := f.calls[0]
	if cl.method != "PUT" ||
		cl.rawPath != "/dns-zones/zone_1/records/drr%2F1" {
		t.Fatalf("call = %+v", cl)
	}
	want := `{"type":"A","name":"@","value":"192.0.2.1","ttl":60}`
	if cl.body != want {
		t.Fatalf("body = %s, want %s", cl.body, want)
	}
}

func TestDeleteRecord(t *testing.T) {
	c, f := newTestClient(t, func(w http.ResponseWriter, _ *http.Request,
		_ int,
	) {
		w.WriteHeader(http.StatusNoContent)
	})

	if err := c.DeleteRecord(context.Background(), "zone_1",
		"drr_1"); err != nil {
		t.Fatal(err)
	}
	cl := f.calls[0]
	if cl.method != "DELETE" || cl.path != "/dns-zones/zone_1/records/drr_1" ||
		cl.body != "" || cl.contentType != "" {
		t.Fatalf("call = %+v", cl)
	}
}

func TestRetries(t *testing.T) {
	tests := []struct {
		name      string
		do        func(*Client) error
		statuses  []int
		retryAft  string
		wantCalls int
		wantErr   int
	}{
		{
			name:      "get retried after 500",
			do:        listRecords,
			statuses:  []int{500, 200},
			wantCalls: 2,
		},
		{
			name:      "get retried after 429",
			do:        listRecords,
			statuses:  []int{429, 429, 200},
			retryAft:  "0",
			wantCalls: 3,
		},
		{
			name:      "get gives up after retries",
			do:        listRecords,
			statuses:  []int{503, 503, 503, 200},
			wantCalls: 3,
			wantErr:   503,
		},
		{
			name:      "long retry-after is not waited for",
			do:        listRecords,
			statuses:  []int{429, 200},
			retryAft:  "300",
			wantCalls: 1,
			wantErr:   429,
		},
		{
			name:      "get not retried after 404",
			do:        listRecords,
			statuses:  []int{404, 200},
			wantCalls: 1,
			wantErr:   404,
		},
		{
			name: "post not retried",
			do: func(c *Client) error {
				_, err := c.CreateRecord(context.Background(), "z",
					RecordInput{Type: "A"})
				return err
			},
			statuses:  []int{500, 201},
			wantCalls: 1,
			wantErr:   500,
		},
		{
			name: "put not retried",
			do: func(c *Client) error {
				_, err := c.UpdateRecord(context.Background(), "z", "r",
					RecordInput{Type: "A"})
				return err
			},
			statuses:  []int{409, 200},
			wantCalls: 1,
			wantErr:   409,
		},
		{
			name: "delete not retried",
			do: func(c *Client) error {
				return c.DeleteRecord(context.Background(), "z", "r")
			},
			statuses:  []int{502, 204},
			wantCalls: 1,
			wantErr:   502,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, f := newTestClient(t, func(w http.ResponseWriter,
				_ *http.Request, n int,
			) {
				st := tt.statuses[n-1]
				if st >= 300 {
					if tt.retryAft != "" {
						w.Header().Set("Retry-After", tt.retryAft)
					}
					problem(w, st, "failed")
					return
				}
				writeJSON(w, st, `{}`)
			})
			err := tt.do(c)
			if len(f.calls) != tt.wantCalls {
				t.Fatalf("calls = %d, want %d", len(f.calls),
					tt.wantCalls)
			}
			if tt.wantErr == 0 {
				if err != nil {
					t.Fatalf("err = %v", err)
				}
				return
			}
			var apiErr *Error
			if !errors.As(err, &apiErr) || apiErr.Status != tt.wantErr {
				t.Fatalf("err = %v, want status %d", err, tt.wantErr)
			}
		})
	}
}

func listRecords(c *Client) error {
	_, err := c.ListRecords(context.Background(), "z")
	return err
}

func TestBudgetExhausted(t *testing.T) {
	c, f := newTestClient(t, func(w http.ResponseWriter, _ *http.Request,
		_ int,
	) {
		w.WriteHeader(http.StatusNoContent)
	}, WithBudget(NewBudget(1, time.Hour)))

	if err := c.DeleteRecord(context.Background(), "z", "r"); err != nil {
		t.Fatal(err)
	}
	err := c.DeleteRecord(context.Background(), "z", "r")
	if !errors.Is(err, ErrBudgetExhausted) {
		t.Fatalf("err = %v, want ErrBudgetExhausted", err)
	}
	// A GET is not retried when the budget is used up.
	if _, err := c.ListRecords(context.Background(), "z"); !errors.Is(err,
		ErrBudgetExhausted) {
		t.Fatalf("err = %v, want ErrBudgetExhausted", err)
	}
	if len(f.calls) != 1 {
		t.Fatalf("calls = %d, want 1", len(f.calls))
	}
	if c.Budget().Remaining() != 0 {
		t.Fatalf("remaining = %d", c.Budget().Remaining())
	}
}

func TestKeyBlockedPausesRequests(t *testing.T) {
	c, f := newTestClient(t, func(w http.ResponseWriter, r *http.Request,
		_ int,
	) {
		if r.Method == http.MethodGet {
			problem(w, 500, "internal_error")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	err := listRecords(c)
	var apiErr *Error
	if !errors.As(err, &apiErr) || apiErr.Code != "internal_error" {
		t.Fatalf("err = %v, want internal_error", err)
	}
	// Not retried, and nothing more is sent until the window ends.
	err = c.DeleteRecord(context.Background(), "z", "r")
	if !errors.Is(err, ErrBudgetExhausted) {
		t.Fatalf("err = %v, want ErrBudgetExhausted", err)
	}
	if len(f.calls) != 1 {
		t.Fatalf("calls = %d, want 1", len(f.calls))
	}
	retryAt := c.Budget().ResetAt()
	if d := time.Until(retryAt); d < DefaultBudgetWindow-time.Minute ||
		d > DefaultBudgetWindow {
		t.Fatalf("paused until %v, want one window from now", retryAt)
	}
}

func TestWriteInternalErrorDoesNotPause(t *testing.T) {
	c, f := newTestClient(t, func(w http.ResponseWriter, _ *http.Request,
		n int,
	) {
		if n == 1 {
			problem(w, 500, "internal_error")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	if err := c.DeleteRecord(context.Background(), "z", "r"); err == nil {
		t.Fatal("expected the 500")
	}
	if err := c.DeleteRecord(context.Background(), "z", "r"); err != nil {
		t.Fatalf("second delete: %v", err)
	}
	if len(f.calls) != 2 {
		t.Fatalf("calls = %d, want 2", len(f.calls))
	}
}

func TestObserver(t *testing.T) {
	o := &recordingObserver{}
	c, _ := newTestClient(t, func(w http.ResponseWriter, _ *http.Request,
		n int,
	) {
		if n == 1 {
			problem(w, 409, "dns_conflict")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}, WithObserver(o))

	_, _ = c.CreateRecord(context.Background(), "z", RecordInput{})
	_ = c.DeleteRecord(context.Background(), "z", "r")

	if len(o.seen) != 2 {
		t.Fatalf("observed = %+v", o.seen)
	}
	if o.seen[0].action != ActionCreateRecord || o.seen[0].err == nil {
		t.Fatalf("first = %+v", o.seen[0])
	}
	if o.seen[1].action != ActionDeleteRecord || o.seen[1].err != nil {
		t.Fatalf("second = %+v", o.seen[1])
	}
}

func TestContextCancelStopsRetry(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	c, f := newTestClient(t, func(w http.ResponseWriter, _ *http.Request,
		_ int,
	) {
		cancel()
		problem(w, 503, "unavailable")
	})
	c.backoff = time.Hour / 1000

	_, err := c.ListRecords(ctx, "z")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if len(f.calls) != 1 {
		t.Fatalf("calls = %d, want 1", len(f.calls))
	}
}
