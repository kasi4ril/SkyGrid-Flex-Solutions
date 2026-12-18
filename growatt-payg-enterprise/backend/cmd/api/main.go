// Package main is the composition root for the SkyGrid Flex Solutions Core API Server.
//
// It wires infrastructure (VFS, PostgreSQL/memory repos, payment/notification adapters),
// application services, transport handlers, router and background worker. All routing
// and business logic live in internal packages; this file only constructs and joins them.
package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/adapters/bytid"
	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/adapters/growatt"
	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/adapters/notifications"
	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/adapters/payments"
	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/adapters/postgres"
	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/adapters/vfs"
	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/domain"
	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/ports"
	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/service"
	httptransport "github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/transport/http"
	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/transport/http/handlers"
	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/transport/http/middleware"
	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/worker"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	port := getEnv("API_PORT", "8080")
	vfsRoot := getEnv("PAYG_VFS_ROOT", "/tmp/payg-vfs-dev")
	pythonEngineURL := getEnv("PYTHON_INTELLIGENCE_URL", "http://localhost:8000")
	jwtSecret := getEnv("JWT_SECRET", "skygrid-enterprise-jwt-master-secret-key-2026")
	appEnv := getEnv("APP_ENV", "development")

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// 1. Atomic POSIX Virtual File System (device blocks, telemetry WAL, snapshots)
	vfsManager, err := vfs.NewVFSManager(vfsRoot)
	if err != nil {
		logger.Error("failed to initialize VFS", "root", vfsRoot, "err", err)
		os.Exit(1)
	}
	logger.Info("atomic POSIX VFS mounted", "root", vfsRoot)

	// 2. PostgreSQL persistence with graceful zero-config memory fallback
	dbURL := getEnv("DATABASE_URL", getEnv("POSTGRES_DSN", ""))
	var pgDB *postgres.PostgresDB
	if dbURL != "" {
		pgDB, err = postgres.NewPostgresDB(dbURL)
		if err != nil {
			logger.Warn("postgres unavailable; using in-memory repositories", "err", err)
		} else {
			defer pgDB.Close()
			mctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			if err := pgDB.RunMigrations(mctx); err != nil {
				logger.Warn("postgres migration warning", "err", err)
			}
			cancel()
		}
	}
	iamRepo := postgres.NewIAMRepository(pgDB.DB())
	erpRepo := postgres.NewERPRepository(pgDB.DB())

	// 3. Application services (transport-independent business logic)
	authService := service.NewAuthService(iamRepo, jwtSecret, appEnv)
	sizingService := service.NewSizingCalculatorService()
	paymentEngine := payments.NewMultiRailPaymentEngine(payments.GatewaySecrets{
		PaystackSecretKey:   getEnv("PAYSTACK_SECRET_KEY", "sk_test_paystack_secret_2026"),
		MoniepointSecretKey: getEnv("MONIEPOINT_SECRET_KEY", "mk_test_moniepoint_2026"),
		OPaySecretKey:       getEnv("OPAY_SECRET_KEY", "op_test_opay_2026"),
	})
	tokenEngine := service.NewOfflineTokenEngine(getEnv("STS_MASTER_SECRET", "skygrid-growatt-sts-master-key-2026"))
	ledgerProcessor := service.NewLedgerProcessor(vfsManager, tokenEngine)
	kycService := service.NewKYCUnderwritingService()
	telemetryProc := service.NewTelemetryHardwareProcessor(
		vfsManager, ledgerProcessor, getEnv("HEARTBEAT_HMAC_SECRET", "skygrid-mqtt-heartbeat-hmac-key-2026"),
	)
	growattCloudClient := growatt.NewClient(
		getEnv("GROWATT_OSS_URL", "https://openapi.growatt.com/v1"),
		getEnv("GROWATT_OSS_TOKEN", ""),
	)
	financeService := service.NewFinanceService(erpRepo, ledgerProcessor, tokenEngine)
	installationService := service.NewInstallationService(erpRepo, financeService)
	maintenanceService := service.NewMaintenanceService(erpRepo, financeService)

	// 4. Transport handlers
	authMiddleware := middleware.NewAuthMiddleware(authService)
	onboardingHandler := handlers.NewStaffOnboardingHandler(iamRepo, authService)
	// Identity verification (Bytid): live when BYTID_API_KEY is set, deterministic dev otherwise.
	var verifier ports.VerificationProvider = bytid.NewAdapter(bytid.Config{
		APIKey:        getEnv("BYTID_API_KEY", ""),
		BaseURL:       getEnv("BYTID_BASE_URL", ""),
		WebhookSecret: getEnv("BYTID_WEBHOOK_SECRET", ""),
		Env:           appEnv,
	})
	notifier := notifications.NewUnifiedNotifier()
	signupService := service.NewSignupService(appEnv, verifier, notifier)
	customerService := service.NewCustomerService(paymentEngine, verifier)
	publicHandler := handlers.NewPublicShowroomHandler(sizingService, iamRepo, authService, signupService, customerService, getEnv("TURNSTILE_SECRET_KEY", ""))
	customerKYCProfileHandler := handlers.NewCustomerKYCProfileHandler(customerService, signupService)
	fintechHandler := handlers.NewFintechPaymentHandler(paymentEngine, ledgerProcessor, kycService)
	adminFieldHandler := handlers.NewAdminAndFieldHandler(telemetryProc)
	analyticsHandler := handlers.NewCustomerAnalyticsHandler(vfsManager, vfsRoot)
	dashboardHandler := handlers.NewCustomerDashboardHandler(vfsManager, vfsRoot, analyticsHandler, customerService, sizingService)
	growattCloudHandler := handlers.NewGrowattCloudHandler(growattCloudClient)
	installationHandler := handlers.NewInstallationHandler(installationService)
	installationRecordService := service.NewInstallationRecordService(customerService)
	// On a valid installation form submit, commission the device through the
	// telemetry/VFS layer and link it to the customer (PREVIEW → LIVE).
	installationRecordService.SetDeviceCommitter(func(rec *domain.InstallationRecord, customerID string) (string, error) {
		deviceID := rec.CustomerReference
		if deviceID == "" {
			deviceID = "DEV-" + rec.ID
		}
		// Pull the installed inverter/battery serials from the assets.
		growattSerial, batterySerial, sealSerial, modelSKU := "", "", "", ""
		earthing := 0.0
		for _, a := range rec.Assets {
			switch a.Kind {
			case domain.AssetKindInverter:
				growattSerial = a.Serial
				if a.Model != "" {
					modelSKU = a.Model
				}
			case domain.AssetKindBattery:
				batterySerial = a.Serial
			}
		}
		for _, t := range rec.Tests {
			if t.Code == service.TestEarthingResistance {
				earthing = t.MeasuredValue
			}
			if t.Code == service.TestTamperSeal && t.Notes != "" {
				sealSerial = t.Notes
			}
		}
		_, _ = telemetryProc.CommissionDevice(service.FieldCommissioningRequest{
			QuoteID:                  rec.WorkOrderNumber,
			ContractID:               rec.CustomerReference,
			DeviceID:                 deviceID,
			FieldEngineerID:          rec.EngineerID,
			GrowattSerial:            growattSerial,
			BatterySerial:            batterySerial,
			LowerShroudSealSerial:    sealSerial,
			ModelSKU:                 modelSKU,
			GPSLat:                   rec.GPSLat,
			GPSLng:                   rec.GPSLng,
			EarthingResistanceOhms:   earthing,
			TamperSwitchVerifiedSeal: earthing > 0 && earthing <= 5.0,
		})
		return deviceID, nil
	})
	installationFieldHandler := handlers.NewInstallationFieldHandler(installationRecordService, customerService)
	maintenanceHandler := handlers.NewMaintenanceHandler(maintenanceService)
	financeHandler := handlers.NewFinanceHandler(financeService)
	aiAdvisorHandler := handlers.NewAIAdvisorHandler(pythonEngineURL, func(tokenStr string) (string, string, []string, bool) {
		claims, err := authService.ValidateAccessToken(tokenStr)
		if err != nil || claims == nil {
			return "", "", nil, false
		}
		role := "customer"
		if len(claims.Roles) > 0 {
			role = claims.Roles[0]
		}
		return claims.UserID, role, claims.Permissions, true
	})

	// 5. Modular Go template web renderer (templates/ + static/)
	templateDir := getEnv("TEMPLATE_DIR", "templates")
	staticDir := getEnv("STATIC_DIR", "static")
	devMode := getEnv("DEV_MODE", "true") == "true"
	webRenderer, err := handlers.NewWebRenderer(templateDir, staticDir, devMode)
	if err != nil {
		logger.Warn("modular WebRenderer unavailable; falling back to static file server", "err", err)
		if _, statErr := os.Stat(staticDir); os.IsNotExist(statErr) {
			if _, innerErr := os.Stat(filepath.Join("backend", "static")); innerErr == nil {
				staticDir = filepath.Join("backend", "static")
			}
		}
		webRenderer = nil
	}

	// 6. Router
	router := httptransport.NewRouter(httptransport.RouterDeps{
		AuthMiddleware:      authMiddleware,
		OnboardingHandler:   onboardingHandler,
		PublicHandler:       publicHandler,
		CustomerKYCProfile:  customerKYCProfileHandler,
		FintechHandler:      fintechHandler,
		AdminFieldHandler:   adminFieldHandler,
		AnalyticsHandler:    analyticsHandler,
		DashboardHandler:    dashboardHandler,
		AIAdvisorHandler:    aiAdvisorHandler,
		GrowattCloudHandler: growattCloudHandler,
		InstallationHandler: installationHandler,
		InstallationField:   installationFieldHandler,
		MaintenanceHandler:  maintenanceHandler,
		FinanceHandler:      financeHandler,
		WebRenderer:         webRenderer,
		StaticDir:           staticDir,
		VFSRoot:             vfsRoot,
		PythonEngineURL:     pythonEngineURL,
	})

	// 7. Seed a reference active contract & commissioned device for end-to-end telemetry.
	seedReferenceDeployment(vfsManager, ledgerProcessor, telemetryProc)

	// 8. Background worker: credit-clock evaluation + stay-alive heartbeats.
	bgWorker := worker.New(logger, ledgerProcessor, telemetryProc, vfsManager, worker.DefaultConfig())
	bgWorker.Start(ctx)
	defer bgWorker.Wait()

	// 9. HTTP server
	srv := &http.Server{
		Addr:         ":" + port,
		Handler:      router,
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 20 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	go func() {
		logger.Info("core api listening", "port", port, "env", appEnv)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.Error("http server terminated unexpectedly", "err", err)
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	logger.Info("shutting down core api")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Error("graceful shutdown failed", "err", err)
	}
}

func seedReferenceDeployment(
	vfsMgr *vfs.VFSManager,
	ledger *service.LedgerProcessor,
	telemetry *service.TelemetryHardwareProcessor,
) {
	deviceID := "DEV-8F3A-GROWATT-00421"
	contractID := "CTR-NG-2026-001"

	ledger.RegisterContract(service.ContractState{
		ContractID:             contractID,
		CustomerID:             "CUST-SHWARJI-001",
		CustomerPhone:          "08030000000",
		DeviceID:               deviceID,
		GrowattSerial:          "GW-SPF5000ES-99881",
		TotalPriceKobo:         4450000 * 100,
		DownPaymentKobo:        1335000 * 100,
		MonthlyInstallmentKobo: 145000 * 100,
		TenureMonths:           24,
		PaidUntilAt:            time.Now().UTC().Add(19 * 24 * time.Hour),
		Status:                 "ACTIVE",
	})

	_, _ = telemetry.CommissionDevice(service.FieldCommissioningRequest{
		QuoteID:                  "QTE-NG-001",
		ContractID:               contractID,
		DeviceID:                 deviceID,
		FieldEngineerID:          "ENG-COREN-001",
		GrowattSerial:            "GW-SPF5000ES-99881",
		BatterySerial:            "LFP-512V-100AH-441",
		EdgeControllerIMEI:       "864209051123456",
		BLEMacAddress:            "AA:BB:CC:8F:3A:21",
		LowerShroudSealSerial:    "SEAL-NG-00421",
		ModelSKU:                 "GROWATT_SPF_5000ES",
		GPSLat:                   7.1904,
		GPSLng:                   8.1297,
		LocalPSHFactor:           4.9,
		RoofAzimuthDeg:           180.0,
		RoofTiltDeg:              15.0,
		EarthingResistanceOhms:   2.1,
		TamperSwitchVerifiedSeal: true,
	})
}

func getEnv(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}
