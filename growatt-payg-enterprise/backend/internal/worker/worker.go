// Package worker runs the background reliability jobs for the PAYG platform:
//   - credit-clock evaluation (T-5d / T-1d reminders, 48h grace period, lockout)
//   - stay-alive heartbeat broadcast (15-minute dead-man's switch)
//
// These jobs never initiate financial actions; they only evaluate contract state
// and publish hardware-safe instructions.
package worker

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"time"

	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/adapters/vfs"
	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/service"
)

// GracePeriodDuration is the 48-hour post-expiry buffer before AC output lockout.
const GracePeriodDuration = 48 * time.Hour

// Config controls how often each background job runs.
type Config struct {
	CreditClockInterval time.Duration // evaluate contract countdown timers
	HeartbeatInterval   time.Duration // broadcast stay-alive heartbeats
}

// DefaultConfig matches the production cadences in Plan.md.
func DefaultConfig() Config {
	return Config{
		CreditClockInterval: 5 * time.Minute,
		HeartbeatInterval:   15 * time.Minute,
	}
}

// EvaluateContractCadence inspects a single contract against the current timestamp
// and returns the new status, relay state, and notification action required.
func EvaluateContractCadence(c service.ContractState, now time.Time) (newStatus string, relayState string, notification string) {
	// Guardrail 1: Never unlock a hardware-tampered inverter via time cadence
	if c.Status == "LOCKED_TAMPER" {
		return "LOCKED_TAMPER", "STANDBY_LOCKED", "CRITICAL_TAMPER_LOCKOUT_ACTIVE"
	}

	// Guardrail 2: Permanently owned systems (36th payment cleared) never expire
	if c.Status == "FULLY_OWNED" {
		return "FULLY_OWNED", "ACTIVE_ON", "NONE"
	}

	timeRemaining := c.PaidUntilAt.Sub(now)

	// Case A: Credit timer has expired
	if timeRemaining <= 0 {
		overdueDuration := now.Sub(c.PaidUntilAt)
		if overdueDuration <= GracePeriodDuration {
			return "GRACE_PERIOD", "ACTIVE_ON", "URGENT_GRACE_PERIOD_WARNING_48H"
		}
		// Past 48-hour grace period -> Lock AC output, keep Solar MPPT active
		return "LOCKED_DEFAULT", "STANDBY_LOCKED", "AC_OUTPUT_LOCKED_DEFAULT_MPPT_CHARGING_ACTIVE"
	}

	// Case B: Active contract with <= 24 hours left (T-1 Day Reminder with DVA details)
	if timeRemaining <= 24*time.Hour {
		return "ACTIVE", "ACTIVE_ON", "REMINDER_T_MINUS_1_DAY_WITH_DVA"
	}

	// Case C: Active contract with <= 5 days left (T-5 Days Push/SMS Reminder)
	if timeRemaining <= 5*24*time.Hour {
		return "ACTIVE", "ACTIVE_ON", "REMINDER_T_MINUS_5_DAYS"
	}

	return "ACTIVE", "ACTIVE_ON", "NONE"
}

// Worker runs the credit-clock and heartbeat job loops.
type Worker struct {
	logger    *slog.Logger
	ledger    *service.LedgerProcessor
	telemetry *service.TelemetryHardwareProcessor
	vfs       *vfs.VFSManager
	cfg       Config
	wg        sync.WaitGroup
}

// New constructs a worker with sensible defaults.
func New(logger *slog.Logger, ledger *service.LedgerProcessor, telemetry *service.TelemetryHardwareProcessor, vfsMgr *vfs.VFSManager, cfg Config) *Worker {
	if logger == nil {
		logger = slog.Default()
	}
	return &Worker{logger: logger, ledger: ledger, telemetry: telemetry, vfs: vfsMgr, cfg: cfg}
}

// Start launches each job loop. Every loop exits when ctx is cancelled.
func (w *Worker) Start(ctx context.Context) {
	w.run(ctx, "credit-clock", w.cfg.CreditClockInterval, w.RunCreditClockCycle)
	w.run(ctx, "stay-alive-heartbeat", w.cfg.HeartbeatInterval, w.BroadcastStayAliveHeartbeats)
}

// Wait blocks until all job loops have returned.
func (w *Worker) Wait() { w.wg.Wait() }

func (w *Worker) run(ctx context.Context, name string, interval time.Duration, job func()) {
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		w.logger.Info("worker job started", "job", name, "interval", interval.String())
		job()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				w.logger.Info("worker job stopped", "job", name)
				return
			case <-ticker.C:
				job()
			}
		}
	}()
}

// RunCreditClockCycle evaluates every active contract against the credit clock and
// syncs state transitions to the device VFS block. Only state transitions write to
// the hardware relay (EEPROM wear protection).
func (w *Worker) RunCreditClockCycle() {
	now := time.Now().UTC()
	contracts := w.ledger.ListActiveContracts()

	for _, c := range contracts {
		newStatus, targetRelayState, notif := EvaluateContractCadence(c, now)

		if newStatus != c.Status {
			_ = w.ledger.UpdateContractStatus(c.ContractID, newStatus)
			w.logger.Info("contract transitioned",
				"contract_id", c.ContractID, "from", c.Status, "to", newStatus, "relay", targetRelayState)

			// Sync updated relay state to VFS state.json only on state transition
			_ = w.vfs.WriteDeviceState(c.DeviceID, vfs.DeviceDynamicState{
				DeviceID:          c.DeviceID,
				RelayState:        targetRelayState,
				TamperSwitchState: "SEALED",
				PaidUntilUnix:     c.PaidUntilAt.Unix(),
				LastHeartbeatUnix: now.Unix(),
				UpdatedAt:         now.Format(time.RFC3339),
			})
		}

		if notif != "NONE" {
			w.logger.Info("dispatch alert", "contract_id", c.ContractID, "phone", c.CustomerPhone, "action", notif)
		}
	}
}

// BroadcastStayAliveHeartbeats emits the 15-minute dead-man's-switch heartbeat for
// every active contract. The edge controller cuts AC output locally if heartbeats stop.
func (w *Worker) BroadcastStayAliveHeartbeats() {
	contracts := w.ledger.ListActiveContracts()
	for _, c := range contracts {
		pkt := w.telemetry.BuildStayAliveHeartbeat(
			c.DeviceID,
			c.ContractID,
			c.PaidUntilAt,
			c.Status,
		)
		payloadBytes, _ := json.Marshal(pkt)
		topic := "devices/" + c.DeviceID + "/heartbeat"
		w.logger.Info("mqtt heartbeat published",
			"topic", topic,
			"write_modbus_transition", pkt.WriteModbusTransition,
			"relay", pkt.TargetRelayState,
			"payload", string(payloadBytes),
		)
	}
}
