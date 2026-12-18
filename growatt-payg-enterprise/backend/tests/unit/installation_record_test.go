package unit_test

import (
	"context"
	"testing"
	"time"

	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/adapters/bytid"
	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/adapters/payments"
	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/domain"
	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/service"
)

func TestCustomerReference_StateCodeSequenceAtKYC(t *testing.T) {
	// State code mapping
	if got := service.StateCode("Kano"); got != "KN" {
		t.Errorf("expected KN, got %s", got)
	}
	if got := service.StateCode("Plateau"); got != "PL" {
		t.Errorf("expected PL, got %s", got)
	}
	if got := service.StateCode("FCT Abuja"); got != "FC" {
		t.Errorf("expected FC, got %s", got)
	}
	if got := service.StateCode("Some Unknown State"); got != "NG" {
		t.Errorf("expected NG for unknown, got %s", got)
	}

	g := service.NewReferenceGenerator()
	if ref := g.Next("Kano"); ref != "KN-SKG-"+time.Now().UTC().Format("2006")+"-000001" {
		t.Errorf("unexpected first Kano ref: %s", ref)
	}
	if ref := g.Next("Kano"); ref != "KN-SKG-"+time.Now().UTC().Format("2006")+"-000002" {
		t.Errorf("unexpected second Kano ref: %s", ref)
	}
	if ref := g.Next("Plateau"); ref != "PL-SKG-"+time.Now().UTC().Format("2006")+"-000001" {
		t.Errorf("expected per-state sequence reset, got %s", ref)
	}
}

func TestInstallationRecord_SubmitValidatesAndGoesLive(t *testing.T) {
	engine := payments.NewMultiRailPaymentEngine(payments.GatewaySecrets{
		PaystackSecretKey: "sk_test", MoniepointSecretKey: "mk_test", OPaySecretKey: "op_test",
	})
	verifier := bytid.NewAdapter(bytid.Config{Env: "development"})
	customers := service.NewCustomerService(engine, verifier)
	ctx := context.Background()

	// Create and KYC-verify a customer so they get a reference.
	profile, _ := customers.CreateCustomer(ctx, &domain.CustomerProfile{
		CustomerID: "CUST-NG-INST001", UserID: "CUST-NG-INST001",
		FirstName: "Musa", LastName: "Ibrahim", FullName: "Musa Ibrahim",
		Phone: "08031234567", Email: "musa@example.com", NINHash: "h", NINLast4: "4556",
		PendingNIN: "11223344556", ContractID: "CTR-NG-2026-0001",
		StateOfResidence: "Kano",
	})
	_, _ = customers.ConfirmContactDetails(ctx, service.ContactDetailsRequest{
		CustomerID: profile.CustomerID, ActivePhone: "08031234567", Email: "musa@example.com",
		StateOfResidence: "Kano", LGA: "Fagge", StreetAddress: "1 Sabon Gari",
	})
	live, _ := customers.StartLiveness(ctx, profile.CustomerID, "")
	if _, err := customers.CompleteKYC(ctx, service.LivenessValidationRequest{
		CustomerID: profile.CustomerID, LivenessSessionID: live.SessionID, BVN: "22345678901",
	}); err != nil {
		t.Fatalf("CompleteKYC failed: %v", err)
	}
	after, _ := customers.GetCustomer(profile.CustomerID)
	if after.CustomerReference == "" {
		t.Fatal("expected customer reference issued at KYC VERIFIED")
	}
	if after.CustomerReference != "KN-SKG-"+time.Now().UTC().Format("2006")+"-000001" {
		t.Errorf("unexpected customer reference: %s", after.CustomerReference)
	}
	if after.DashboardState != domain.DashboardPreview {
		t.Fatalf("expected PREVIEW after KYC, got %s", after.DashboardState)
	}

	records := service.NewInstallationRecordService(customers)
	rec, err := records.ScheduleInstallation(ctx, after.CustomerReference, "ENG-1", "Engr. Danladi", nil, "ops@skygrid.ng")
	if err != nil {
		t.Fatalf("ScheduleInstallation failed: %v", err)
	}
	if rec.JobState != domain.InstallStateScheduled {
		t.Errorf("expected SCHEDULED, got %s", rec.JobState)
	}
	// Manager approves final price
	if _, err := records.ApproveFinalPrice(rec.ID, "manager@skygrid.ng", 4500000*100, "final approved"); err != nil {
		t.Fatalf("ApproveFinalPrice failed: %v", err)
	}

	now := time.Now().UTC()
	// Valid submission payload
	valid := service.SubmitFormInput{
		RecordID:          rec.ID,
		EngineerName:      "Engr. Danladi",
		EngineerSignature: "sig-abc",
		EngineerComment:   "Installed and tested, all good",
		InstalledAt:       &now,
		GPSLat:            12.0022, GPSLng: 8.5919,
		Assets: []domain.InstalledAsset{
			{Kind: domain.AssetKindInverter, Type: "HYBRID", Model: "Growatt SPF 5000ES", Brand: "Growatt", CapacityValue: 5, CapacityUnit: "kVA", Serial: "GW-001"},
			{Kind: domain.AssetKindPanel, Type: "MONO_PERK", Model: "550W", CapacityValue: 550, CapacityUnit: "W", Quantity: 10},
			{Kind: domain.AssetKindBattery, Type: "LIFEPO4", Model: "GBLI 5001", CapacityValue: 10.24, CapacityUnit: "kWh", Serial: "LFP-001"},
			{Kind: domain.AssetKindProtection, Type: "DC_ISOLATOR", Model: "600V 32A", CapacityValue: 32, CapacityUnit: "A"},
		},
		Tests: []domain.InstallationTest{
			{Code: service.TestEarthingResistance, MeasuredValue: 2.1, Unit: "Ohms", Threshold: "<=5.0"},
			{Code: service.TestInverterFaultCode, MeasuredValue: 0},
			{Code: service.TestPVVoc, MeasuredValue: 420, Unit: "V"},
			{Code: service.TestPVIsc, MeasuredValue: 13, Unit: "A"},
			{Code: service.TestBatteryVoltage, MeasuredValue: 52.4, Unit: "V"},
			{Code: service.TestBatterySoC, MeasuredValue: 60, Unit: "%"},
			{Code: service.TestACVoltage, MeasuredValue: 230, Unit: "V"},
			{Code: service.TestACFrequency, MeasuredValue: 50, Unit: "Hz"},
			{Code: service.TestInsulationResistance, MeasuredValue: 5, Unit: "MOhm"},
			{Code: service.TestTamperSeal, MeasuredBool: true},
			{Code: service.TestHeartbeatHandshake, MeasuredBool: true},
		},
		Photos: []domain.InstallationPhoto{
			{PhotoType: domain.PhotoBatteryInverterSetup, PhotoURL: "https://img/1.jpg", UploadedAt: now},
			{PhotoType: domain.PhotoHouseExterior, PhotoURL: "https://img/2.jpg", UploadedAt: now},
		},
	}

	// Missing photos → REWORK_REQUIRED, dashboard stays PREVIEW
	bad := valid
	bad.Photos = valid.Photos[:1]
	bad.IdempotencyKey = "k1"
	resBad, err := records.SubmitInstallationForm(ctx, bad)
	if err != nil {
		t.Fatalf("Submit (bad) failed: %v", err)
	}
	if resBad.Passed {
		t.Fatal("expected submission with 1 photo to fail")
	}
	if resBad.Record.JobState != domain.InstallStateReworkNeeded {
		t.Errorf("expected REWORK_REQUIRED, got %s", resBad.Record.JobState)
	}
	if p, _ := customers.GetCustomer(profile.CustomerID); p.DashboardState != domain.DashboardPreview {
		t.Errorf("dashboard must stay PREVIEW after failed submit, got %s", p.DashboardState)
	}

	// Failing earthing test (client claims passed=false) — server catches >5Ω
	badEarthing := valid
	badEarthing.Photos = valid.Photos
	badEarthing.Tests = append([]domain.InstallationTest(nil), valid.Tests...)
	badEarthing.Tests[0].MeasuredValue = 8.5 // unsafe
	badEarthing.IdempotencyKey = "k2"
	resEarthing, _ := records.SubmitInstallationForm(ctx, badEarthing)
	if resEarthing.Passed {
		t.Fatal("expected earthing > 5Ω to fail server-side")
	}

	// Valid submission → COMPLETED, dashboard LIVE
	valid.IdempotencyKey = "k3"
	res, err := records.SubmitInstallationForm(ctx, valid)
	if err != nil {
		t.Fatalf("SubmitInstallationForm failed: %v", err)
	}
	if !res.Passed {
		t.Fatalf("expected valid submission to pass, failures: %v", res.FailureReasons)
	}
	if res.Record.JobState != domain.InstallStateCompleted {
		t.Errorf("expected COMPLETED, got %s", res.Record.JobState)
	}
	liveProfile, _ := customers.GetCustomer(profile.CustomerID)
	if liveProfile.DashboardState != domain.DashboardLive {
		t.Errorf("expected dashboard LIVE after installation, got %s", liveProfile.DashboardState)
	}
	// Completed installation is terminal
	if _, err := records.SubmitInstallationForm(ctx, valid); err != service.ErrInstallationAlreadyDone {
		t.Errorf("expected ErrInstallationAlreadyDone, got %v", err)
	}
	// Verify server recomputed Passed on stored tests
	for _, ts := range res.Record.Tests {
		if !ts.Passed {
			t.Errorf("expected test %s to be marked passed server-side", ts.Code)
		}
	}
	// Customer assets lookup by reference
	assets, err := records.CustomerAssets(after.CustomerReference)
	if err != nil || len(assets.Assets) == 0 {
		t.Errorf("expected customer assets by reference, got %v err %v", assets, err)
	}
}
