package integration_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/adapters/bytid"
	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/adapters/notifications"
	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/domain"
	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/service"
	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/transport/http/handlers"
)

func TestPublicShowroomHandler_RegisterCustomer(t *testing.T) {
	calculator := service.NewSizingCalculatorService()
	verifier := bytid.NewAdapter(bytid.Config{Env: "development"})
	customers := service.NewCustomerService(nil, verifier)
	signup := service.NewSignupService("development", verifier, notifications.NewUnifiedNotifier())
	h := handlers.NewPublicShowroomHandler(calculator, signup, customers)

	// Step 1: NIN lookup + phone OTP dispatch
	otpBody, _ := json.Marshal(map[string]any{"nin": "11223344556", "phone": "08031234567"})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/public/signup/send-otp", bytes.NewReader(otpBody))
	w := httptest.NewRecorder()
	h.HandleSignupSendOTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK on send-otp, got %d: %s", w.Code, w.Body.String())
	}
	var otpResp map[string]any
	_ = json.NewDecoder(w.Body).Decode(&otpResp)
	signupID, _ := otpResp["signup_id"].(string)
	devCode, _ := otpResp["dev_code"].(string)
	if signupID == "" || devCode == "" {
		t.Fatalf("expected signup_id and dev_code, got %v", otpResp)
	}

	// Step 2: Verify phone OTP — returns a short-lived verification token
	verifyBody, _ := json.Marshal(map[string]any{"signup_id": signupID, "code": devCode})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/public/signup/verify-otp", bytes.NewReader(verifyBody))
	w = httptest.NewRecorder()
	h.HandleSignupVerifyOTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK on verify-otp, got %d: %s", w.Code, w.Body.String())
	}
	var verifyResp map[string]any
	_ = json.NewDecoder(w.Body).Decode(&verifyResp)
	otpToken, _ := verifyResp["otp_verification_token"].(string)
	if otpToken == "" {
		t.Fatalf("expected otp_verification_token, got %v", verifyResp)
	}

	// Step 3: Register the customer with the OTP token
	payload := map[string]any{
		"nin":                    "11223344556",
		"first_name":             "Fatima",
		"last_name":              "Bello",
		"phone":                  "08031234567",
		"email":                  "f.bello@example.com",
		"password":               "SecurePass2026!",
		"otp_verification_token": otpToken,
		"state_region":           "Abuja FCT",
		"street_address":         "Plot 14 Gana St, Maitama",
		"gps_lat":                9.0765,
		"gps_lng":                7.3986,
		"package_name":           "5.4 kWp Executive Solar Home",
		"down_payment_ngn":       "₦1,890,000",
		"monthly_installment":    "₦175,000",
		"total_asset_cost":       "₦6,300,000",
	}
	body, _ := json.Marshal(payload)
	req = httptest.NewRequest(http.MethodPost, "/api/v1/public/register-customer", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	h.HandleRegisterCustomer(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("expected status 201 Created, got %d: %s", w.Code, w.Body.String())
	}

	var res map[string]any
	if err := json.NewDecoder(w.Body).Decode(&res); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	if res["status"] != "success" {
		t.Errorf("expected status 'success', got %v", res["status"])
	}
	// Identity comes from the NIMC record for NIN 11223344556.
	if res["full_name"] != "Babatunde Ifeanyi Adeyemi" {
		t.Errorf("expected NIMC full_name, got %v", res["full_name"])
	}
	// No wallet / DVA is created at signup — it is gated behind KYC + liveness.
	if res["wallet_provisioned"] != false {
		t.Errorf("expected wallet_provisioned=false at signup, got %v", res["wallet_provisioned"])
	}
	if dva, ok := res["dva"]; ok && dva != nil {
		t.Errorf("expected no DVA at signup, got %v", dva)
	}
	if res["kyc_status"] != string(domain.KYCStatusNotStarted) {
		t.Errorf("expected kyc_status NOT_STARTED, got %v", res["kyc_status"])
	}
	if res["dashboard_state"] != string(domain.DashboardLocked) {
		t.Errorf("expected dashboard_state LOCKED, got %v", res["dashboard_state"])
	}
}

func TestPublicShowroomHandler_RegisterCustomer_RequiresOTP(t *testing.T) {
	calculator := service.NewSizingCalculatorService()
	h := handlers.NewPublicShowroomHandler(calculator)

	payload := map[string]any{
		"nin":        "11223344556",
		"first_name": "Fatima",
		"last_name":  "Bello",
		"phone":      "08031234567",
		"email":      "no.otp@example.com",
		"password":   "SecurePass2026!",
	}
	body, _ := json.Marshal(payload)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/public/register-customer", bytes.NewReader(body))
	w := httptest.NewRecorder()
	h.HandleRegisterCustomer(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when OTP verification token is missing, got %d: %s", w.Code, w.Body.String())
	}
}

func TestPublicShowroomHandler_VerifyNIN(t *testing.T) {
	calculator := service.NewSizingCalculatorService()
	verifier := bytid.NewAdapter(bytid.Config{Env: "development"})
	h := handlers.NewPublicShowroomHandler(calculator, verifier)

	// Test 1: Verify known demo NIN
	req := httptest.NewRequest(http.MethodGet, "/api/v1/public/verify-nin?nin=11223344556", nil)
	w := httptest.NewRecorder()
	h.HandleVerifyNIN(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d: %s", w.Code, w.Body.String())
	}

	var res map[string]any
	if err := json.NewDecoder(w.Body).Decode(&res); err != nil {
		t.Fatalf("failed to decode json: %v", err)
	}

	if res["first_name"] != "Babatunde" || res["last_name"] != "Adeyemi" {
		t.Errorf("expected Babatunde Adeyemi, got %v %v", res["first_name"], res["last_name"])
	}
	if res["gender"] != "Male" {
		t.Errorf("expected Male, got %v", res["gender"])
	}
	if res["dob"] != "1988-06-14" {
		t.Errorf("expected 1988-06-14, got %v", res["dob"])
	}
	if _, ok := res["state_region"]; ok {
		t.Errorf("expected no state_region from the provider (state/LGA are customer-entered), got %v", res["state_region"])
	}
	if _, ok := res["lga"]; ok {
		t.Errorf("expected no lga from the provider, got %v", res["lga"])
	}

	// Test 2: Invalid length returns 400
	badReq := httptest.NewRequest(http.MethodGet, "/api/v1/public/verify-nin?nin=123", nil)
	badW := httptest.NewRecorder()
	h.HandleVerifyNIN(badW, badReq)

	if badW.Code != http.StatusBadRequest {
		t.Errorf("expected 400 Bad Request for short NIN, got %d", badW.Code)
	}
}
