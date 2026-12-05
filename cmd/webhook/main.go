// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 s0undy

// Command webhook is an ExternalDNS webhook provider for HostUp DNS.
package main

import (
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"git.josefssonit.se/s0undy/external-dns-hostup-webhook/internal/hostup"
	"git.josefssonit.se/s0undy/external-dns-hostup-webhook/internal/hostup/api"
	"git.josefssonit.se/s0undy/external-dns-hostup-webhook/internal/hostup/provider"
	"git.josefssonit.se/s0undy/external-dns-hostup-webhook/internal/metrics"
	"git.josefssonit.se/s0undy/external-dns-hostup-webhook/internal/server"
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

// run starts both sockets and blocks until a signal arrives on sig or the
// metrics socket fails. The probes report unready once it returns.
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
		api.WithObserver(m),
		api.WithUserAgent("external-dns-hostup-webhook/"+Version))
	if err != nil {
		return fmt.Errorf("cannot create HostUp client: %w", err)
	}
	m.RegisterBudget(client.Budget())
	p := provider.New(cfg, client, m)

	status := &server.Status{}
	status.SetHealthy(true)
	defer func() {
		status.SetHealthy(false)
		status.SetReady(false)
	}()
	slog.Info("starting metrics socket", "address",
		sockets.MetricsAddress())
	failed := make(chan error, 1)
	go func() {
		failed <- server.NewMetricsSocket(status, m.Registry()).
			Serve(*sockets, nil)
	}()

	slog.Info("starting webhook socket", "address",
		sockets.WebhookAddress())
	started := make(chan struct{})
	// StartHTTPApi exits the process itself if it cannot listen.
	go webhookapi.StartHTTPApi(webhookapi.ServerOptions{
		Provider:     p,
		StartedChan:  started,
		ProviderPort: sockets.WebhookAddress(),
		ReadTimeout:  sockets.ReadTimeoutDuration(),
		WriteTimeout: sockets.WriteTimeoutDuration(),
	})
	select {
	case <-started:
		status.SetReady(true)
	case err := <-failed:
		return fmt.Errorf("metrics socket stopped: %w", err)
	}

	select {
	case s := <-sig:
		slog.Info("shutting down", "signal", s.String())
		return nil
	case err := <-failed:
		return fmt.Errorf("metrics socket stopped: %w", err)
	}
}

func setupLogging(debug bool) {
	level := slog.LevelInfo
	if debug {
		level = slog.LevelDebug
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr,
		&slog.HandlerOptions{Level: level})))
}
