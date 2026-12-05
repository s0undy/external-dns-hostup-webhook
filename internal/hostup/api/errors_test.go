// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 s0undy

package api

import (
	"strings"
	"testing"
)

func TestParseError(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
		want   Error
		msg    string
	}{
		{
			name:   "problem details",
			status: 400,
			body: `{"type":"https://developer.hostup.se/errors/` +
				`invalid_request","title":"Bad","status":400,` +
				`"detail":"ttl must be between 60 and 86400.",` +
				`"code":"invalid_request","requestId":"r1",` +
				`"errors":[{"pointer":"/ttl","detail":"too low",` +
				`"code":"invalid_request"}]}`,
			want: Error{
				Status: 400, Code: "invalid_request", Title: "Bad",
				Detail:    "ttl must be between 60 and 86400.",
				RequestID: "r1",
				Fields: []FieldError{{
					Pointer: "/ttl", Detail: "too low",
					Code: "invalid_request",
				}},
			},
			msg: "HostUp API error 400 invalid_request: ttl must be " +
				"between 60 and 86400. [/ttl: too low] (request r1)",
		},
		{
			name:   "plain error shape",
			status: 415,
			body: `{"error":"Unsupported","message":"use JSON",` +
				`"code":"UNSUPPORTED_MEDIA_TYPE","requestId":"r2"}`,
			want: Error{
				Status: 415, Code: "UNSUPPORTED_MEDIA_TYPE",
				Detail: "use JSON", RequestID: "r2",
			},
			msg: "HostUp API error 415 UNSUPPORTED_MEDIA_TYPE: use JSON " +
				"(request r2)",
		},
		{
			name:   "html body",
			status: 404,
			body:   "<html>" + strings.Repeat("x", 300) + "</html>",
			want: Error{
				Status: 404,
				Detail: "<html>" + strings.Repeat("x", 194) + "...",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := parseError(tt.status, []byte(tt.body))
			if got.Status != tt.want.Status || got.Code != tt.want.Code ||
				got.Title != tt.want.Title ||
				got.Detail != tt.want.Detail ||
				got.RequestID != tt.want.RequestID ||
				len(got.Fields) != len(tt.want.Fields) {
				t.Fatalf("got %+v, want %+v", *got, tt.want)
			}
			for i := range got.Fields {
				if got.Fields[i] != tt.want.Fields[i] {
					t.Fatalf("field %d = %+v, want %+v", i,
						got.Fields[i], tt.want.Fields[i])
				}
			}
			if tt.msg != "" && got.Error() != tt.msg {
				t.Fatalf("Error() = %q, want %q", got.Error(), tt.msg)
			}
		})
	}
}
