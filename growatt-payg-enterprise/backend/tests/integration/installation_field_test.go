package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/adapters/bytid"
	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/adapters/payments"
	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/domain"
	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/service"
	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/transport/http/handlers"
)

func TestFieldInstallationHandler_EndToEnd(t *testing.T) {
	ctx := context.Background()
	engine := payments.NewMultiRailPaymentEngine(payments.GatewaySecrets{
		PaystackSecretKey: "sk_test", MoniepointSecretKey: "mk_test", OPaySecretKey: "op_test",
	})
	verifier := bytid.NewAdapter(bytid.Config{Env: "development"})
	customers := service.NewCustomerService(engine, verifier)
	records := service.NewInstallationRecordService(customers)
	h := handlers.NewInstallationFieldHandler(records, customers)

	// Seed a KYC-verified customer with a reference (Kano)
	profile, _ := customers.CreateCustomer(ctx, &domain.CustomerProfile{
		CustomerID: "CUST-NG-FLD001", UserID: "CUST-NG-FLD001",
		FirstName: "Musa", LastName: "Ibrahim", FullName: "Musa Ibrahim",
		Phone: "08031234567", Email: "musa.fld@example.com", NINHash: "h", NINLast4: "4556",
		PendingNIN: "11223344556", ContractID: "CTR-NG-2026-0001", StateOfResidence: "Kano",
	})
	_, _ = customers.ConfirmContactDetails(ctx, service.ContactDetailsRequest{
		CustomerID: profile.CustomerID, ActivePhone: "08031234567", Email: "musa.fld@example.com",
		StateOfResidence: "Kano", LGA: "Fagge", StreetAddress: "1 Sabon Gari",
	})
	live, _ := customers.StartLiveness(ctx, profile.CustomerID, "")
	_, _ = customers.CompleteKYC(ctx, service.LivenessValidationRequest{
		CustomerID: profile.CustomerID, LivenessSessionID: live.SessionID, BVN: "22345678901",
	})
	after, _ := customers.GetCustomer(profile.CustomerID)
	ref := after.CustomerReference
	if ref == "" {
		t.Fatal("customer reference not issued")
	}

	// Lookup by reference
	req := httptest.NewRequest(http.MethodGet, "/api/v1/field/customers/lookup?ref="+ref, nil)
	w := httptest.NewRecorder()
	h.HandleLookup(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("lookup expected 200, got %d: %s", w.Code, w.Body.String())
	}

	// Schedule the installation
	schBody, _ := json.Marshal(map[string]any{"engineer_id": "ENG-1", "engineer_name": "Engr. Danladi"})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/field/installations/"+ref+"/schedule", bytes.NewReader(schBody))
	w = httptest.NewRecorder()
	h.HandleSchedule(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("schedule expected 201, got %d: %s", w.Code, w.Body.String())
	}
	var schResp map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &schResp)
	rec := schResp["installation"].(map[string]any)
	recID := rec["id"].(string)

	// Approve price
	priceBody, _ := json.Marshal(map[string]any{"approved_price_kobo": 4500000 * 100, "approved_by": "manager@skygrid.ng"})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/field/installations/"+recID+"/approve-price", bytes.NewReader(priceBody))
	w = httptest.NewRecorder()
	h.HandleApprovePrice(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("approve-price expected 200, got %d: %s", w.Code, w.Body.String())
	}

	// Prefill
	req = httptest.NewRequest(http.MethodGet, "/api/v1/field/installations/"+recID, nil)
	w = httptest.NewRecorder()
	h.HandleGetInstallation(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "approved_price_kobo") {
		t.Fatalf("prefill expected 200 with approved price, got %d: %s", w.Code, w.Body.String())
	}

	// Submit the form
	now := time.Now().UTC()
	form := map[string]any{
		"engineer_name":      "Engr. Danladi",
		"engineer_signature": "sig-xyz",
		"engineer_comment":   "All tested ok",
		"installed_at":       now.Format(time.RFC3339),
		"gps_lat":            12.0022, "gps_lng": 8.5919,
		"installed_assets": []map[string]any{
			{"kind": "INVERTER", "type": "HYBRID", "model": "Growatt SPF 5000ES", "capacity_value": 5, "capacity_unit": "kVA", "serial": "GW-001"},
			{"kind": "PANEL", "type": "MONO_PERK", "model": "550W", "capacity_value": 550, "capacity_unit": "W", "quantity": 10},
			{"kind": "BATTERY", "type": "LIFEPO4", "model": "GBLI 5001", "capacity_value": 10.24, "capacity_unit": "kWh", "serial": "LFP-001"},
		},
		"tests": []map[string]any{
			{"code": "EARTHING_RESISTANCE", "measured_value": 2.1}, {"code": "INVERTER_FAULT_CODE", "measured_value": 0},
			{"code": "PV_STRING_VOC", "measured_value": 420}, {"code": "PV_STRING_ISC", "measured_value": 13},
			{"code": "BATTERY_VOLTAGE", "measured_value": 52.4}, {"code": "BATTERY_SOC", "measured_value": 60},
			{"code": "AC_OUTPUT_VOLTAGE", "measured_value": 230}, {"code": "AC_OUTPUT_FREQUENCY", "measured_value": 50},
			{"code": "INSULATION_RESISTANCE", "measured_value": 5}, {"code": "TAMPER_SEAL_SEALED", "measured_bool": true},
			{"code": "HEARTBEAT_HANDSHAKE", "measured_bool": true},
		},
		"photos": []map[string]any{
			{"photo_type": "BATTERY_INVERTER_SETUP", "photo_url": "https://img/1.jpg"},
			{"photo_type": "HOUSE_EXTERIOR", "photo_url": "https://img/2.jpg"},
		},
		"idempotency_key": "idem-1",
	}
	formBody, _ := json.Marshal(form)
	req = httptest.NewRequest(http.MethodPost, "/api/v1/field/installations/"+recID+"/record", bytes.NewReader(formBody))
	w = httptest.NewRecorder()
	h.HandleSubmitForm(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("submit expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var res map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &res)
	if res["passed"] != true {
		t.Fatalf("expected passed true, got %v (%v)", res["passed"], res["failure_reasons"])
	}
	if res["dashboard_state"] != "LIVE" {
		t.Errorf("expected dashboard LIVE after completion, got %v", res["dashboard_state"])
	}

	// Customer assets endpoint by reference
	req = httptest.NewRequest(http.MethodGet, "/api/v1/customers/"+ref+"/assets", nil)
	w = httptest.NewRecorder()
	h.HandleCustomerAssets(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("assets expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "Growatt SPF 5000ES") {
		t.Errorf("expected installed assets in passport")
	}
}
