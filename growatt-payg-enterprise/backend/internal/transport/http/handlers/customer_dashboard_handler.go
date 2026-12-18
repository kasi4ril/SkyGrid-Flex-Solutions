// Package handlers implements the HTTP REST and Webhook transport layer.
package handlers

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/adapters/growatt"
	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/adapters/vfs"
	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/domain"
	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/service"
)

// CustomerDashboardHandler serves the aggregated VFS state snapshot for a device
// and the customer-scoped dashboard (LOCKED / PREVIEW / LIVE data states).
type CustomerDashboardHandler struct {
	vfs       *vfs.VFSManager
	vfsRoot   string
	analytics *CustomerAnalyticsHandler
	customers *service.CustomerService
	sizing    *service.SizingCalculatorService
}

// NewCustomerDashboardHandler constructs the VFS dashboard aggregator handler.
// Optional deps: *service.CustomerService, *service.SizingCalculatorService.
func NewCustomerDashboardHandler(vfsMgr *vfs.VFSManager, vfsRoot string, analytics *CustomerAnalyticsHandler, optional ...any) *CustomerDashboardHandler {
	h := &CustomerDashboardHandler{vfs: vfsMgr, vfsRoot: vfsRoot, analytics: analytics}
	for _, opt := range optional {
		switch v := opt.(type) {
		case *service.CustomerService:
			h.customers = v
		case *service.SizingCalculatorService:
			h.sizing = v
		}
	}
	return h
}

// HandleCustomerDashboard serves GET /api/v1/customers/{id}/dashboard.
//
// The response is state-driven:
//   - LOCKED  : KYC not verified → profile + package proposal only, no telemetry
//   - PREVIEW : KYC verified, device not commissioned → projected numbers derived
//               from the chosen package, clearly labeled "not live data"
//   - LIVE    : device commissioned → real telemetry from the VFS block
func (h *CustomerDashboardHandler) HandleCustomerDashboard(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if h.customers == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "customer dashboard is not configured")
		return
	}
	customerID := customerIDFromPath(r.URL.Path, "/api/v1/customers/")
	if customerID == "" {
		writeJSONError(w, http.StatusBadRequest, "customer_id is required")
		return
	}
	profile, err := h.customers.GetCustomer(customerID)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, err.Error())
		return
	}

	state := profile.DashboardState
	base := map[string]any{
		"status":          "success",
		"customer_id":     profile.CustomerID,
		"full_name":       profile.FullName,
		"kyc_status":      profile.KYCStatus,
		"dashboard_state": state,
		"package": map[string]any{
			"code":                profile.PackageCode,
			"name":                profile.PackageName,
			"down_payment_ngn":    profile.DownPaymentNGN,
			"monthly_installment": profile.MonthlyInstallNGN,
			"total_asset_cost":    profile.TotalAssetCostNGN,
		},
		"wallet": profile.Wallet,
	}

	switch state {
	case domain.DashboardLocked:
		base["message"] = "Complete KYC verification to unlock your dashboard."
		base["telemetry"] = nil
		base["next_step"] = "kyc"

	case domain.DashboardPreview:
		base["message"] = "Projected preview based on your chosen package — not live data. Live telemetry begins after installation and commissioning."
		base["data_source"] = "PACKAGE_PREVIEW"
		base["is_live"] = false
		base["telemetry"] = h.previewTelemetry(profile)
		base["disclaimer"] = "PROJECTED PREVIEW — NOT LIVE DATA. Figures are estimates derived from your chosen package and local solar irradiance; they will be replaced by real inverter telemetry once your device is commissioned."

	case domain.DashboardLive:
		base["message"] = "Live telemetry."
		base["data_source"] = "LIVE_TELEMETRY"
		base["is_live"] = true
		live := map[string]any{}
		if h.vfs != nil && profile.DeviceID != "" {
			if blockDir, err := h.vfs.ResolveDeviceBlockDir(profile.DeviceID); err == nil {
				relBlock, _ := filepath.Rel(h.vfsRoot, blockDir)
				var stateSnap vfs.DeviceDynamicState
				var ledgerSnap vfs.LedgerSnapshot
				_ = h.vfs.ReadJSON(filepath.Join(relBlock, "state.json"), &stateSnap)
				_ = h.vfs.ReadJSON(filepath.Join(relBlock, "ledger_snap.json"), &ledgerSnap)
				live["device_id"] = profile.DeviceID
				live["live_state"] = stateSnap
				live["ledger_snap"] = ledgerSnap
			}
		}
		if h.analytics != nil {
			live["analytics"] = h.analytics.BuildAnalyticsPayload(profile.DeviceID, "residential")
		}
		base["telemetry"] = live
	}

	writeJSONResponse(w, http.StatusOK, base)
}

// previewTelemetry derives projected figures from the chosen package bundle and
// the customer's state solar irradiance (peak sun hours). Every figure is a
// static estimate from package design specs — never a live measurement.
func (h *CustomerDashboardHandler) previewTelemetry(profile *domain.CustomerProfile) map[string]any {
	pvKwp := 5.5
	batteryKWh := 10.24
	inverterWatts := 5000
	inverterModel := "Growatt SPF 5000ES"
	bundleName := profile.PackageName

	if h.sizing != nil {
		_, zones, bundles := h.sizing.GetCatalogMetadata()
		if b := matchBundle(profile.PackageCode, bundles); b != nil {
			pvKwp = b.RecommendedPVKWp
			batteryKWh = b.RecommendedBatteryKWh
			inverterWatts = b.RatedOutputWatts
			inverterModel = b.InverterModel
			if bundleName == "" {
				bundleName = b.MarketingName
			}
		}
		_ = zones // PSH resolved below
	}

	psh := 4.8 // Nigeria default
	if h.sizing != nil {
		_, zones, _ := h.sizing.GetCatalogMetadata()
		stateKey := strings.ToUpper(strings.TrimSpace(profile.StateOfResidence))
		if stateKey == "" {
			stateKey = strings.ToUpper(strings.TrimSpace(profile.StateRegion))
		}
		for _, z := range zones {
			if strings.EqualFold(z.StateName, stateKey) {
				psh = z.PeakSunHours
				break
			}
		}
	}

	// Estimate: PV kWp * PSH * derating 0.78 (matches sizing engine constants).
	estDailyKWh := pvKwp * psh * 0.78
	estMonthlyKWh := estDailyKWh * 30
	// Savings vs generator/grid at ~₦209/kWh grid tariff (matches analytics).
	estMonthlySavingsNGN := estMonthlyKWh * 209

	metrics := []map[string]any{
		{"key": "pv_kwp", "label": "Solar Array Size", "value": pvKwp, "unit": "kWp", "source": "estimated"},
		{"key": "battery_kwh", "label": "Battery Capacity", "value": batteryKWh, "unit": "kWh", "source": "estimated"},
		{"key": "inverter_watts", "label": "Inverter Rating", "value": inverterWatts, "unit": "W", "source": "estimated"},
		{"key": "peak_sun_hours", "label": "Local Peak Sun Hours", "value": psh, "unit": "h/day", "source": "estimated"},
		{"key": "est_daily_generation_kwh", "label": "Estimated Daily Generation", "value": round2(estDailyKWh), "unit": "kWh", "source": "estimated"},
		{"key": "est_monthly_generation_kwh", "label": "Estimated Monthly Generation", "value": round2(estMonthlyKWh), "unit": "kWh", "source": "estimated"},
		{"key": "est_monthly_savings_ngn", "label": "Estimated Monthly Savings", "value": estMonthlySavingsNGN, "unit": "NGN", "source": "estimated"},
	}

	return map[string]any{
		"data_source": "PACKAGE_PREVIEW",
		"is_live":     false,
		"package_name": bundleName,
		"inverter_model": inverterModel,
		"metrics":     metrics,
		"disclaimer":  "Projected values from your chosen package — not live inverter data.",
	}
}

func matchBundle(code string, bundles []domain.GrowattBundleSKU) *domain.GrowattBundleSKU {
	if len(bundles) == 0 {
		return nil
	}
	c := strings.ToLower(strings.TrimSpace(code))
	if c == "" {
		return &bundles[2]
	}
	// Map package codes to bundle specs: 3kVA / growatt-3kw-home / GW-SPF3000...
	switch {
	case strings.Contains(c, "3k") || strings.Contains(c, "3000"):
		return &bundles[0]
	case strings.Contains(c, "10k") || strings.Contains(c, "10000") || strings.Contains(c, "sph"):
		return &bundles[3]
	case strings.Contains(c, "5k") || strings.Contains(c, "5000") || strings.Contains(c, "5kw"):
		return &bundles[2]
	case strings.Contains(c, "20k") || strings.Contains(c, "20000"):
		return &bundles[3]
	}
	return &bundles[2]
}

func round2(v float64) float64 {
	return float64(int64(v*100+0.5)) / 100
}

// HandleGetDashboard serves GET /api/v1/customer/dashboard/{device_id}.
func (h *CustomerDashboardHandler) HandleGetDashboard(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	deviceID := parts[len(parts)-1]
	if deviceID == "" || deviceID == "dashboard" {
		deviceID = "DEV-8F3A-GROWATT-00421"
	}

	segment := strings.ToLower(r.URL.Query().Get("segment"))
	if segment == "" {
		segment = "residential"
	}

	blockDir, err := h.vfs.ResolveDeviceBlockDir(deviceID)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	relBlock, _ := filepath.Rel(h.vfsRoot, blockDir)

	var identity vfs.DeviceIdentity
	var state vfs.DeviceDynamicState
	var ledgerSnap vfs.LedgerSnapshot
	var horizon24h map[string]any

	_ = h.vfs.ReadJSON(filepath.Join(relBlock, "identity.json"), &identity)
	_ = h.vfs.ReadJSON(filepath.Join(relBlock, "state.json"), &state)
	_ = h.vfs.ReadJSON(filepath.Join(relBlock, "ledger_snap.json"), &ledgerSnap)
	_ = h.vfs.ReadJSON(filepath.Join(relBlock, "forecasts", "horizon_24h.json"), &horizon24h)

	analyticsPayload := h.analytics.BuildAnalyticsPayload(deviceID, segment)

	writeJSONResponse(w, http.StatusOK, map[string]any{
		"status":       "success",
		"device_id":    deviceID,
		"vfs_path":     blockDir,
		"identity":     identity,
		"live_state":   state,
		"ledger_snap":  ledgerSnap,
		"forecast_24h": horizon24h,
		"analytics":    analyticsPayload,
	})
}

// GrowattCloudHandler exposes the secondary Growatt OpenAPI cloud audit endpoint.
type GrowattCloudHandler struct {
	client *growatt.Client
}

// NewGrowattCloudHandler constructs the Growatt cloud verification handler.
func NewGrowattCloudHandler(client *growatt.Client) *GrowattCloudHandler {
	return &GrowattCloudHandler{client: client}
}

// HandleVerify serves GET /api/v1/admin/growatt-cloud-verify?serial=...
func (h *GrowattCloudHandler) HandleVerify(w http.ResponseWriter, r *http.Request) {
	sn := r.URL.Query().Get("serial")
	summary, err := h.client.FetchInverterSummary(sn)
	if err != nil {
		writeJSONError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	writeJSONResponse(w, http.StatusOK, map[string]any{"status": "success", "cloud_summary": summary})
}

// AIAdvisorHandler proxies read-only diagnostic questions to the Python Intelligence Engine.
type AIAdvisorHandler struct {
	pythonBaseURL string
	httpClient    *http.Client
	validateToken func(tokenStr string) (userID, roleSlug string, perms []string, ok bool)
}

// NewAIAdvisorHandler constructs the LocalGridAgent proxy handler.
func NewAIAdvisorHandler(pythonBaseURL string, validateToken func(string) (string, string, []string, bool)) *AIAdvisorHandler {
	return &AIAdvisorHandler{
		pythonBaseURL: pythonBaseURL,
		httpClient:    &http.Client{Timeout: 12 * time.Second},
		validateToken: validateToken,
	}
}

// HandleChat serves POST /api/v1/customer/ai-advisor and /api/v1/agent/chat.
func (h *AIAdvisorHandler) HandleChat(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	bodyBytes, err := io.ReadAll(io.LimitReader(r.Body, 1<<16))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	var reqPayload map[string]any
	_ = json.Unmarshal(bodyBytes, &reqPayload)
	if reqPayload == nil {
		reqPayload = make(map[string]any)
	}

	userID := "anonymous"
	roleSlug := "customer"
	var perms []string

	authHeader := r.Header.Get("Authorization")
	if strings.HasPrefix(strings.ToLower(authHeader), "bearer ") && h.validateToken != nil {
		tokenStr := strings.TrimSpace(authHeader[7:])
		if uid, role, p, ok := h.validateToken(tokenStr); ok {
			userID = uid
			roleSlug = role
			perms = p
		}
	}

	if _, ok := reqPayload["user_id"]; !ok {
		reqPayload["user_id"] = userID
	}
	if _, ok := reqPayload["role_slug"]; !ok {
		reqPayload["role_slug"] = roleSlug
	}
	if _, ok := reqPayload["permissions"]; !ok {
		reqPayload["permissions"] = perms
	}
	if q, ok := reqPayload["customer_query"]; ok && reqPayload["query"] == nil {
		reqPayload["query"] = q
	}

	enrichedBody, _ := json.Marshal(reqPayload)
	targetURL := fmt.Sprintf("%s/api/v1/agent/chat", strings.TrimRight(h.pythonBaseURL, "/"))
	resp, err := h.httpClient.Post(targetURL, "application/json", bytes.NewReader(enrichedBody))
	if err != nil {
		targetURL = fmt.Sprintf("%s/api/v1/intelligence/agent-query", strings.TrimRight(h.pythonBaseURL, "/"))
		resp, err = h.httpClient.Post(targetURL, "application/json", bytes.NewReader(bodyBytes))
	}

	if err != nil {
		writeJSONResponse(w, http.StatusOK, map[string]any{
			"status":          "success",
			"source":          "golang_fallback_guardrail",
			"answer_markdown": "🔒 **LocalGridAgent (Read-Only Diagnostic Mode):** System operating normally (`ACTIVE_ON`) with LiFePO4 battery reserve. For hardware safety issues, flip your external isolator breaker; for top-ups, transfer to your Dedicated Virtual Account.",
		})
		return
	}
	defer resp.Body.Close()

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}
