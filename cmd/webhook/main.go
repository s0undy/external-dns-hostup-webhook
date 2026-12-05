// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 s0undy

// Command webhook is an ExternalDNS webhook provider for HostUp DNS.
package main

import (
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
	sockets, err := server.NewSocketOptions()
	if err != nil {
		fatal("cannot read socket options", err)
	}
	cfg, err := hostup.NewConfiguration()
	if err != nil {
		fatal("cannot read provider configuration", err)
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
		fatal("cannot create HostUp client", err)
	}
	m.RegisterBudget(client.Budget())
	p := provider.New(cfg, client, m)

	status := &server.Status{}
	status.SetHealthy(true)
	slog.Info("starting metrics socket", "address",
		sockets.MetricsAddress())
	go func() {
		err := server.NewMetricsSocket(status, m.Registry()).
			Serve(*sockets, nil)
		fatal("metrics socket stopped", err)
	}()

	slog.Info("starting webhook socket", "address",
		sockets.WebhookAddress())
	started := make(chan struct{})
	go webhookapi.StartHTTPApi(webhookapi.ServerOptions{
		Provider:     p,
		StartedChan:  started,
		ProviderPort: sockets.WebhookAddress(),
		ReadTimeout:  sockets.ReadTimeoutDuration(),
		WriteTimeout: sockets.WriteTimeoutDuration(),
	})
	<-started
	status.SetReady(true)

	waitForSignal(status)
}

func setupLogging(debug bool) {
	level := slog.LevelInfo
	if debug {
		level = slog.LevelDebug
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr,
		&slog.HandlerOptions{Level: level})))
}

// waitForSignal blocks until SIGINT or SIGTERM and then clears the health
// flags.
func waitForSignal(status *server.Status) {
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	s := <-sig
	slog.Info("shutting down", "signal", s.String())
	status.SetHealthy(false)
	status.SetReady(false)
}

func fatal(msg string, err error) {
	slog.Error(msg, "error", err)
	os.Exit(1)
}
