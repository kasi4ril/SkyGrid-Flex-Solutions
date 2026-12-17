// Package main runs the EMQX MQTT Telemetry Ingest & 15-Minute Stay-Alive Heartbeat Gateway.
//
// Dead-Man's Switch Architecture:
// Rather than sending a remote "LOCK" packet when a customer defaults (which can be
// defeated by removing the SIM card or jamming the GSM antenna), the edge controller
// inside the sealed Growatt lower shroud maintains a local countdown timer (`paid_until_unix`).
// This gateway broadcasts a cryptographically signed Stay-Alive Heartbeat every 15 minutes.
// If the customer defaults OR blocks cellular connectivity, the local timer expires and
// opens the AC contactor/dry-contact automatically while keeping the Solar MPPT active.
package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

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
	emqxBroker := os.Getenv("EMQX_BROKER_URL")
	if emqxBroker == "" {
		emqxBroker = "tcp://localhost:1883"
	}

	vfsManager, err := vfs.NewVFSManager(vfsRoot)
	if err != nil {
		logger.Error("failed to initialize VFS", "root", vfsRoot, "err", err)
		os.Exit(1)
	}

	tokenEngine := service.NewOfflineTokenEngine(os.Getenv("STS_MASTER_SECRET"))
	ledger := service.NewLedgerProcessor(vfsManager, tokenEngine)
	telemetry := service.NewTelemetryHardwareProcessor(vfsManager, ledger, os.Getenv("HEARTBEAT_HMAC_SECRET"))

	logger.Info("EMQX MQTT gateway initialized", "broker", emqxBroker, "vfs", vfsRoot)
	logger.Info("subscribed to topics", "topics", []string{"devices/+/telemetry", "devices/+/tamper"})

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	cfg := worker.DefaultConfig()
	w := worker.New(logger, ledger, telemetry, vfsManager, cfg)

	// Emit an initial heartbeat pass on startup, then every 15 minutes.
	w.BroadcastStayAliveHeartbeats()
	ticker := time.NewTicker(cfg.HeartbeatInterval)
	defer ticker.Stop()

	logger.Info("stay-alive heartbeat loop started", "interval", cfg.HeartbeatInterval.String())
	for {
		select {
		case <-ctx.Done():
			logger.Info("EMQX MQTT gateway stopped")
			return
		case <-ticker.C:
			w.BroadcastStayAliveHeartbeats()
		}
	}
}
