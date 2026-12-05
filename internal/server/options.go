// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 s0undy

// Package server runs the metrics and health socket.
package server

import (
	"net"
	"strconv"
	"time"

	"github.com/codingconcepts/env"
)

// SocketOptions are the addresses and timeouts of both sockets.
type SocketOptions struct {
	// Webhook socket: ExternalDNS only, keep it on localhost.
	WebhookHost string `env:"WEBHOOK_HOST" default:"localhost"`
	WebhookPort uint16 `env:"WEBHOOK_PORT" default:"8888"`
	// Metrics and health socket, reached by the kubelet probes.
	MetricsHost string `env:"METRICS_HOST" default:"0.0.0.0"`
	MetricsPort uint16 `env:"METRICS_PORT" default:"8080"`
	// Socket timeouts in milliseconds.
	ReadTimeout  int `env:"READ_TIMEOUT" default:"60000"`
	WriteTimeout int `env:"WRITE_TIMEOUT" default:"60000"`
	// Milliseconds that requests in progress get to finish on shutdown;
	// keep it below the pod's terminationGracePeriodSeconds.
	ShutdownTimeout int `env:"SHUTDOWN_TIMEOUT" default:"25000"`
}

// NewSocketOptions reads the socket options from the environment.
func NewSocketOptions() (*SocketOptions, error) {
	o := &SocketOptions{}
	if err := env.Set(o); err != nil {
		return nil, err
	}
	return o, nil
}

// WebhookAddress returns the webhook socket address.
func (o SocketOptions) WebhookAddress() string {
	return net.JoinHostPort(o.WebhookHost, strconv.Itoa(int(o.WebhookPort)))
}

// MetricsAddress returns the metrics socket address.
func (o SocketOptions) MetricsAddress() string {
	return net.JoinHostPort(o.MetricsHost, strconv.Itoa(int(o.MetricsPort)))
}

// ReadTimeoutDuration returns the read timeout.
func (o SocketOptions) ReadTimeoutDuration() time.Duration {
	return time.Duration(o.ReadTimeout) * time.Millisecond
}

// WriteTimeoutDuration returns the write timeout.
func (o SocketOptions) WriteTimeoutDuration() time.Duration {
	return time.Duration(o.WriteTimeout) * time.Millisecond
}

// ShutdownTimeoutDuration returns the shutdown timeout.
func (o SocketOptions) ShutdownTimeoutDuration() time.Duration {
	return time.Duration(o.ShutdownTimeout) * time.Millisecond
}
