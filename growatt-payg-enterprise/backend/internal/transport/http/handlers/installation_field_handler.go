// Package handlers implements the HTTP REST and Webhook transport layer.
package handlers

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/domain"
	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/service"
	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/transport/http/middleware"
)

// InstallationFieldHandler exposes the field installation form endpoints:
//
//	GET  /api/v1/field/customers/lookup?ref=KN-SKG-2026-000001
//	POST /api/v1/field/installations/{ref}/schedule      (ops/admin)
//	POST /api/v1/field/installations/{id}/approve-price  (manager)
//	GET  /api/v1/field/installations/{id}                (engineer prefill)
//	POST /api/v1/field/installations/{id}/record         (engineer submits form)
//	GET  /api/v1/customers/{ref}/assets                  (hardware passport)
type InstallationFieldHandler struct {
	records   *service.InstallationRecordService
	customers *service.CustomerService
}

// NewInstallationFieldHandler constructs the field installation handler.
func NewInstallationFieldHandler(records *service.InstallationRecordService, customers *service.CustomerService) *InstallationFieldHandler {
	return &InstallationFieldHandler{records: records, customers: customers}
}

// HandleLookup serves GET /api/v1/field/customers/lookup?ref=...
func (h *InstallationFieldHandler) HandleLookup(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	ref := strings.TrimSpace(r.URL.Query().Get("ref"))
	if ref == "" {
		writeJSONError(w, http.StatusBadRequest, "ref query parameter is required")
		return
	}
	profile, err := h.customers.GetCustomerByReference(ref)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, "customer reference not found")
		return
	}
	resp := map[string]any{
		"status": "success",
		"customer": map[string]any{
			"customer_id":        profile.CustomerID,
			"customer_reference": profile.CustomerReference,
			"full_name":          profile.FullName,
			"phone":              profile.Phone,
			"email":              profile.Email,
			"state_of_residence": profile.StateOfResidence,
			"address":            profile.StreetAddress,
			"gps_lat":            profile.GPSLat,
			"gps_lng":            profile.GPSLng,
			"kyc_status":         profile.KYCStatus,
			"dashboard_state":    profile.DashboardState,
			"package_name":       profile.PackageName,
		},
	}
	if rec, err := h.records.GetByReference(ref); err == nil {
		resp["installation"] = rec
	}
	writeJSONResponse(w, http.StatusOK, resp)
}

// HandleSchedule serves POST /api/v1/field/installations/{ref}/schedule
func (h *InstallationFieldHandler) HandleSchedule(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	ref := segmentAfter(r.URL.Path, "/api/v1/field/installations/")
	if ref == "" {
		writeJSONError(w, http.StatusBadRequest, "customer reference is required")
		return
	}
	var req struct {
		EngineerID    string `json:"engineer_id"`
		EngineerName  string `json:"engineer_name"`
		ScheduledDate string `json:"scheduled_date,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid request payload")
		return
	}
	var scheduled *time.Time
	if strings.TrimSpace(req.ScheduledDate) != "" {
		if t, err := time.Parse(time.RFC3339, req.ScheduledDate); err == nil {
			scheduled = &t
		}
	}
	assignedBy := "system"
	if claims, ok := middleware.GetClaims(r.Context()); ok && claims != nil {
		if claims.Email != "" {
			assignedBy = claims.Email
		}
	}
	rec, err := h.records.ScheduleInstallation(r.Context(), ref, strings.TrimSpace(req.EngineerID), strings.TrimSpace(req.EngineerName), scheduled, assignedBy)
	if err != nil {
		writeInstallErr(w, err)
		return
	}
	writeJSONResponse(w, http.StatusCreated, map[string]any{"status": "success", "installation": rec})
}

// HandleApprovePrice serves POST /api/v1/field/installations/{id}/approve-price
func (h *InstallationFieldHandler) HandleApprovePrice(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	id := segmentAfter(r.URL.Path, "/api/v1/field/installations/")
	if idx := strings.Index(id, "/"); idx >= 0 {
		id = id[:idx]
	}
	if id == "" {
		writeJSONError(w, http.StatusBadRequest, "installation id is required")
		return
	}
	var req struct {
		ApprovedPriceKobo int64  `json:"approved_price_kobo"`
		ApprovedBy        string `json:"approved_by"`
		Notes             string `json:"notes,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid request payload")
		return
	}
	if claims, ok := middleware.GetClaims(r.Context()); ok && claims != nil && claims.Email != "" {
		req.ApprovedBy = claims.Email
	}
	rec, err := h.records.ApproveFinalPrice(id, strings.TrimSpace(req.ApprovedBy), req.ApprovedPriceKobo, req.Notes)
	if err != nil {
		writeInstallErr(w, err)
		return
	}
	writeJSONResponse(w, http.StatusOK, map[string]any{"status": "success", "installation": rec})
}

// HandleGetInstallation serves GET /api/v1/field/installations/{id} (engineer prefill)
func (h *InstallationFieldHandler) HandleGetInstallation(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	id := segmentAfter(r.URL.Path, "/api/v1/field/installations/")
	rec, err := h.records.GetByID(id)
	if err != nil {
		if r2, e2 := h.records.GetByReference(id); e2 == nil {
			rec = r2
		} else {
			writeJSONError(w, http.StatusNotFound, err.Error())
			return
		}
	}
	writeJSONResponse(w, http.StatusOK, map[string]any{
		"status":       "success",
		"installation": rec,
		"approved_price_kobo": rec.ApprovedPriceKobo,
		"editable":     !rec.IsTerminal(),
	})
}

// HandleSubmitForm serves POST /api/v1/field/installations/{id}/record
func (h *InstallationFieldHandler) HandleSubmitForm(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	id := segmentAfter(r.URL.Path, "/api/v1/field/installations/")
	if idx := strings.Index(id, "/"); idx >= 0 {
		id = id[:idx]
	}
	if id == "" {
		writeJSONError(w, http.StatusBadRequest, "installation id or reference is required")
		return
	}
	if strings.Contains(id, "/") {
		// path is .../{id}/record → strip trailing segment
		parts := strings.Split(strings.Trim(id, "/"), "/")
		id = parts[0]
	}

	var req service.SubmitFormInput
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid installation form payload: "+err.Error())
		return
	}
	req.RecordID = id
	if claims, ok := middleware.GetClaims(r.Context()); ok && claims != nil {
		if req.EngineerID == "" {
			req.EngineerID = claims.UserID
		}
		if req.EngineerName == "" && claims.Email != "" {
			req.EngineerName = claims.Email
		}
	}

	res, err := h.records.SubmitInstallationForm(r.Context(), req)
	if err != nil {
		writeInstallErr(w, err)
		return
	}
	status := http.StatusOK
	if !res.Passed {
		status = http.StatusUnprocessableEntity
	}
	writeJSONResponse(w, status, map[string]any{
		"status":             "success",
		"passed":             res.Passed,
		"message":            submitMessage(res),
		"failure_reasons":    res.FailureReasons,
		"dashboard_state":    res.DashboardState,
		"installation":       res.Record,
	})
}

func submitMessage(res *domain.SubmissionResult) string {
	if res.Passed {
		return "Installation verified and completed. Customer dashboard is now LIVE."
	}
	return "Installation requires rework: fix the failed checks and resubmit."
}

// HandleCustomerAssets serves GET /api/v1/customers/{ref}/assets
func (h *InstallationFieldHandler) HandleCustomerAssets(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	ref := segmentAfter(r.URL.Path, "/api/v1/customers/")
	if idx := strings.Index(ref, "/"); idx > 0 {
		ref = ref[:idx]
	}
	if ref == "" {
		writeJSONError(w, http.StatusBadRequest, "customer reference is required")
		return
	}
	rec, err := h.records.CustomerAssets(ref)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSONResponse(w, http.StatusOK, map[string]any{
		"status":            "success",
		"customer_reference": rec.CustomerReference,
		"job_state":         rec.JobState,
		"installed_at":      rec.InstalledAt,
		"installed_assets":  rec.Assets,
		"tests":             rec.Tests,
		"photos":            rec.Photos,
		"engineer_name":     rec.EngineerName,
		"engineer_comment":  rec.EngineerComment,
		"approved_price_kobo": rec.ApprovedPriceKobo,
	})
}

func segmentAfter(path, prefix string) string {
	clean := strings.TrimPrefix(path, prefix)
	clean = strings.Trim(clean, "/")
	parts := strings.Split(clean, "/")
	if len(parts) == 0 {
		return ""
	}
	return parts[0]
}

func writeInstallErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, service.ErrInstallationRecordNotFound):
		writeJSONError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, service.ErrInstallationAlreadyDone):
		writeJSONError(w, http.StatusConflict, err.Error())
	default:
		writeJSONError(w, http.StatusBadRequest, err.Error())
	}
}
