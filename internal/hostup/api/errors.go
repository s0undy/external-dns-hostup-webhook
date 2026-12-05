// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 s0undy

package api

import (
	"encoding/json"
	"fmt"
	"strings"
)

// maxErrorDetail caps the length of a non-JSON error body kept in Detail.
const maxErrorDetail = 200

// FieldError points at the request field an error is about.
type FieldError struct {
	Pointer string `json:"pointer"`
	Detail  string `json:"detail"`
	Code    string `json:"code"`
}

// Error is an error answer from the HostUp API. Most endpoints answer with
// RFC 7807 Problem Details; a few answer {error, message, code}.
type Error struct {
	Status    int
	Code      string
	Title     string
	Detail    string
	RequestID string
	Fields    []FieldError
}

func (e *Error) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "HostUp API error %d", e.Status)
	if e.Code != "" {
		fmt.Fprintf(&b, " %s", e.Code)
	}
	if e.Detail != "" {
		fmt.Fprintf(&b, ": %s", e.Detail)
	}
	for _, f := range e.Fields {
		fmt.Fprintf(&b, " [%s: %s]", f.Pointer, f.Detail)
	}
	if e.RequestID != "" {
		fmt.Fprintf(&b, " (request %s)", e.RequestID)
	}
	return b.String()
}

type errorBody struct {
	Code      string       `json:"code"`
	Title     string       `json:"title"`
	Detail    string       `json:"detail"`
	Message   string       `json:"message"`
	RequestID string       `json:"requestId"`
	Errors    []FieldError `json:"errors"`
}

func parseError(status int, body []byte) *Error {
	e := &Error{Status: status}
	var eb errorBody
	if err := json.Unmarshal(body, &eb); err != nil {
		text := strings.TrimSpace(string(body))
		if len(text) > maxErrorDetail {
			text = text[:maxErrorDetail] + "..."
		}
		e.Detail = text
		return e
	}
	e.Code = eb.Code
	e.Title = eb.Title
	e.Detail = eb.Detail
	if e.Detail == "" {
		e.Detail = eb.Message
	}
	e.RequestID = eb.RequestID
	e.Fields = eb.Errors
	return e
}
