// Package main runs the automated Credit Clock & Lockout Enforcement Worker.
//
// The job logic itself lives in internal/worker so it can be unit-tested and can
// also run in-process inside the API server. This binary runs it as a standalone
// process for deployments that separate the scheduler from the API.
package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/adapters/vfs"
	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/service"
	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/worker"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	vfsRoot := os.Getenv("PAYG_VFS_ROOT")
	if vfsRoot == "" {
		vfsRoot = "/tmp/payg-vfs-dev"
	}

	vfsManager, err := vfs.NewVFSManager(vfsRoot)
	if err != nil {
		logger.Error("failed to mount VFS", "root", vfsRoot, "err", err)
		os.Exit(1)
	}

	tokenEngine := service.NewOfflineTokenEngine(os.Getenv("STS_MASTER_SECRET"))
	ledger := service.NewLedgerProcessor(vfsManager, tokenEngine)
	telemetry := service.NewTelemetryHardwareProcessor(vfsManager, ledger, os.Getenv("HEARTBEAT_HMAC_SECRET"))

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	cfg := worker.DefaultConfig()
	w := worker.New(logger, ledger, telemetry, vfsManager, cfg)
	logger.Info("credit clock worker booting", "interval", cfg.CreditClockInterval.String())
	w.Start(ctx)
	<-ctx.Done()
	w.Wait()
	logger.Info("credit clock worker stopped")
}
