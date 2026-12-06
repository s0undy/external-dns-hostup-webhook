// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 s0undy

// Command webhook is an ExternalDNS webhook provider for HostUp DNS.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"git.josefssonit.se/s0undy/external-dns-hostup-webhook/internal/hostup"
	"git.josefssonit.se/s0undy/external-dns-hostup-webhook/internal/hostup/api"
	"git.josefssonit.se/s0undy/external-dns-hostup-webhook/internal/hostup/provider"
	"git.josefssonit.se/s0undy/external-dns-hostup-webhook/internal/metrics"
	"git.josefssonit.se/s0undy/external-dns-hostup-webhook/internal/server"
	"github.com/prometheus/client_golang/prometheus"
	webhookapi "sigs.k8s.io/external-dns/provider/webhook/api"
)

var (
	// Version is set at build time.
	Version = "dev"
	// Gitsha is the commit the binary was built from, set at build time.
	Gitsha = "none"
)

func main() {
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	if err := run(sig); err != nil {
		slog.Error("webhook stopped", "error", err)
		os.Exit(1)
	}
}

// run reads the configuration and serves the webhook until a signal
// arrives on sig.
func run(sig <-chan os.Signal) error {
	sockets, err := server.NewSocketOptions()
	if err != nil {
		return fmt.Errorf("cannot read socket options: %w", err)
	}
	cfg, err := hostup.NewConfiguration()
	if err != nil {
		return fmt.Errorf("cannot read provider configuration: %w", err)
	}
	setupLogging(cfg.Debug)
	slog.Info("starting HostUp webhook", "version", Version,
		"commit", Gitsha)
	if cfg.DryRun {
		slog.Warn("DRY_RUN is set: changes will be logged, not applied")
	}

	m := metrics.New()
	client, err := api.New(cfg.APIKey,
		api.WithBudget(api.NewBudget(cfg.RequestBudget,
			api.DefaultBudgetWindow)),
		api.WithObserver(m),
		api.WithUserAgent("external-dns-hostup-webhook/"+Version))
	if err != nil {
		return fmt.Errorf("cannot create HostUp client: %w", err)
	}
	m.RegisterBudget(client.Budget())
	p := provider.New(cfg, client, m)
	return serve(sig, *sockets, webhookHandler(p), m.Registry())
}

// webhookHandler serves the routes of ExternalDNS's StartHTTPApi, which
// cannot be shut down.
func webhookHandler(p *provider.HostUpProvider) http.Handler {
	ws := &webhookapi.WebhookServer{Provider: p}
	mux := http.NewServeMux()
	mux.HandleFunc("/", ws.NegotiateHandler)
	mux.HandleFunc(webhookapi.UrlRecords, ws.RecordsHandler)
	mux.HandleFunc(webhookapi.UrlAdjustEndpoints, ws.AdjustEndpointsHandler)
	return mux
}

// serve runs both sockets until a signal arrives on sig or a socket
// fails. On a signal the probes turn unready and requests in progress get
// the shutdown timeout to finish.
func serve(
	sig <-chan os.Signal, o server.SocketOptions, webhook http.Handler,
	registry *prometheus.Registry,
) error {
	status := &server.Status{}
	status.SetHealthy(true)
	defer func() {
		status.SetHealthy(false)
		status.SetReady(false)
	}()
	failed := make(chan error, 2)
	slog.Info("starting metrics socket", "address", o.MetricsAddress())
	go func() {
		err := server.NewMetricsSocket(status, registry).Serve(o, nil)
		failed <- fmt.Errorf("metrics socket stopped: %w", err)
	}()

	slog.Info("starting webhook socket", "address", o.WebhookAddress())
	l, err := net.Listen("tcp", o.WebhookAddress())
	if err != nil {
		return fmt.Errorf("cannot listen on the webhook socket: %w", err)
	}
	srv := &http.Server{
		Handler:      webhook,
		ReadTimeout:  o.ReadTimeoutDuration(),
		WriteTimeout: o.WriteTimeoutDuration(),
	}
	go func() {
		failed <- fmt.Errorf("webhook socket stopped: %w", srv.Serve(l))
	}()
	status.SetReady(true)

	select {
	case err := <-failed:
		return err
	case s := <-sig:
		slog.Info("shutting down", "signal", s.String(),
			"timeout", o.ShutdownTimeoutDuration())
	}
	status.SetHealthy(false)
	status.SetReady(false)
	ctx, cancel := context.WithTimeout(context.Background(),
		o.ShutdownTimeoutDuration())
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		return fmt.Errorf("requests still in progress at shutdown: %w",
			err)
	}
	return nil
}

func setupLogging(debug bool) {
	level := slog.LevelInfo
	if debug {
		level = slog.LevelDebug
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr,
		&slog.HandlerOptions{Level: level})))
}
