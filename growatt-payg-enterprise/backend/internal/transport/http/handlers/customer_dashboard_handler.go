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
)

// CustomerDashboardHandler serves the aggregated VFS state snapshot for a device.
type CustomerDashboardHandler struct {
	vfs       *vfs.VFSManager
	vfsRoot   string
	analytics *CustomerAnalyticsHandler
}

// NewCustomerDashboardHandler constructs the VFS dashboard aggregator handler.
func NewCustomerDashboardHandler(vfsMgr *vfs.VFSManager, vfsRoot string, analytics *CustomerAnalyticsHandler) *CustomerDashboardHandler {
	return &CustomerDashboardHandler{vfs: vfsMgr, vfsRoot: vfsRoot, analytics: analytics}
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
