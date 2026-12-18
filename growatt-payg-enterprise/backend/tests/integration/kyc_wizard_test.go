package integration_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/adapters/bytid"
	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/adapters/notifications"
	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/adapters/payments"
	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/adapters/vfs"
	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/domain"
	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/service"
	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/transport/http/handlers"
)

type kycTestEnv struct {
	customers *service.CustomerService
	kyc       *handlers.CustomerKYCProfileHandler
	dash      *handlers.CustomerDashboardHandler
	profile   *domain.CustomerProfile
}

func setupKYCEnv(t *testing.T) *kycTestEnv {
	t.Helper()
	engine := payments.NewMultiRailPaymentEngine(payments.GatewaySecrets{
		PaystackSecretKey: "sk_test", MoniepointSecretKey: "mk_test", OPaySecretKey: "op_test",
	})
	verifier := bytid.NewAdapter(bytid.Config{Env: "development"})
	customers := service.NewCustomerService(engine, verifier)
	sizing := service.NewSizingCalculatorService()

	// Registration normally creates this profile; mirror the stored shape.
	profile, err := customers.CreateCustomer(t.Context(), &domain.CustomerProfile{
		CustomerID: "CUST-NG-KYCTEST1", UserID: "CUST-NG-KYCTEST1",
		FirstName: "Babatunde", MiddleName: "Ifeanyi", LastName: "Adeyemi",
		FullName: "Babatunde Ifeanyi Adeyemi", DOB: "1988-06-14", Gender: "Male",
		Phone: "08031234567", Email: "b.abs@example.com",
		NINHash: "hash", NINLast4: "4556", PendingNIN: "11223344556",
		ContractID:  "CTR-NG-2026-0001",
		PackageCode: "5kVA", PackageName: "5.0 kVA / 10.24 kWh LiFePO4",
	})
	if err != nil {
		t.Fatalf("CreateCustomer failed: %v", err)
	}

	vfsMgr, _ := vfs.NewVFSManager(t.TempDir())
	dash := handlers.NewCustomerDashboardHandler(vfsMgr, t.TempDir(), handlers.NewCustomerAnalyticsHandler(vfsMgr, t.TempDir()), customers, sizing)
	kyc := handlers.NewCustomerKYCProfileHandler(customers, service.NewSignupService("development", verifier, notifications.NewUnifiedNotifier()))
	return &kycTestEnv{customers: customers, kyc: kyc, dash: dash, profile: profile}
}

func postJSON(t *testing.T, h http.HandlerFunc, path string, body map[string]any) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	b, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h(w, req)
	var res map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &res)
	return w, res
}

func TestKYCWizard_ContactThenLivenessThenWalletAndDashboardStates(t *testing.T) {
	env := setupKYCEnv(t)
	id := env.profile.CustomerID

	// Dashboard is LOCKED before KYC
	req := httptest.NewRequest(http.MethodGet, "/api/v1/customers/"+id+"/dashboard", nil)
	w := httptest.NewRecorder()
	env.dash.HandleCustomerDashboard(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("dashboard expected 200, got %d", w.Code)
	}
	var dash map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &dash)
	if dash["dashboard_state"] != "LOCKED" {
		t.Errorf("expected LOCKED dashboard before KYC, got %v", dash["dashboard_state"])
	}
	if dash["telemetry"] != nil {
		t.Errorf("expected no telemetry while LOCKED, got %v", dash["telemetry"])
	}

	// Liveness cannot start before contact details are confirmed
	w, _ = postJSON(t, env.kyc.HandleStartLiveness, "/api/v1/customers/"+id+"/kyc/liveness/start", map[string]any{})
	if w.Code != http.StatusPreconditionRequired {
		t.Fatalf("expected 428 before contact confirmation, got %d: %s", w.Code, w.Body.String())
	}

	// Step 1: confirm contact details (state/LGA are customer-entered)
	w, _ = postJSON(t, env.kyc.HandleConfirmContact, "/api/v1/customers/"+id+"/kyc/contact", map[string]any{
		"active_phone": "08031234567", "email": "b.abs@example.com",
		"state_of_residence": "Lagos", "lga": "Ikeja", "street_address": "12 Allen Ave",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("contact confirm expected 200, got %d: %s", w.Code, w.Body.String())
	}

	// Step 2: start hosted liveness
	w, liveness := postJSON(t, env.kyc.HandleStartLiveness, "/api/v1/customers/"+id+"/kyc/liveness/start", map[string]any{})
	if w.Code != http.StatusOK {
		t.Fatalf("start liveness expected 200, got %d: %s", w.Code, w.Body.String())
	}
	sessionID, _ := liveness["liveness_session_id"].(string)
	if sessionID == "" {
		t.Fatalf("expected liveness_session_id, got %v", liveness)
	}

	// Step 3: complete liveness + face-match → KYC VERIFIED, wallet provisioned
	w, done := postJSON(t, env.kyc.HandleCompleteKYC, "/api/v1/customers/"+id+"/kyc/liveness/complete", map[string]any{
		"liveness_session_id": sessionID, "bvn": "22345678901",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("complete kyc expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if done["kyc_status"] != "VERIFIED" {
		t.Errorf("expected VERIFIED, got %v", done["kyc_status"])
	}
	if done["wallet_provisioned"] != true {
		t.Errorf("expected wallet_provisioned true, got %v", done["wallet_provisioned"])
	}

	// Dashboard is now PREVIEW with clearly-labelled projected metrics, not live data
	req = httptest.NewRequest(http.MethodGet, "/api/v1/customers/"+id+"/dashboard", nil)
	w = httptest.NewRecorder()
	env.dash.HandleCustomerDashboard(w, req)
	_ = json.Unmarshal(w.Body.Bytes(), &dash)
	if dash["dashboard_state"] != "PREVIEW" {
		t.Errorf("expected PREVIEW dashboard after KYC, got %v", dash["dashboard_state"])
	}
	if dash["is_live"] != false {
		t.Errorf("expected is_live=false in PREVIEW, got %v", dash["is_live"])
	}
	if dash["data_source"] != "PACKAGE_PREVIEW" {
		t.Errorf("expected data_source PACKAGE_PREVIEW, got %v", dash["data_source"])
	}
	if dash["disclaimer"] == nil {
		t.Errorf("expected an explicit non-live disclaimer in PREVIEW")
	}
	// Status endpoint should report next_step done
	req = httptest.NewRequest(http.MethodGet, "/api/v1/customers/"+id+"/kyc/status", nil)
	w = httptest.NewRecorder()
	env.kyc.HandleGetKYCStatus(w, req)
	var status map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &status)
	if status["next_step"] != "done" {
		t.Errorf("expected next_step done, got %v", status["next_step"])
	}
}
