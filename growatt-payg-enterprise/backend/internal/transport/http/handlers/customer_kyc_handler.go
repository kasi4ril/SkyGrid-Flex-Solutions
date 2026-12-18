// Package handlers implements the HTTP REST and Webhook transport layer.
package handlers

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/domain"
	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/service"
)

// CustomerKYCProfileHandler exposes customer onboarding profile, the KYC wizard
// (contact → liveness → biometric face-match) and the customer dashboard payload.
//
// Endpoints under /api/v1/customers/{customer_id}:
//
//	GET  /profile                 → profile, kyc_status, dashboard_state, wallet
//	PUT  /profile                 → edit editable fields (state/LGA/address/phone/email)
//	POST /kyc/contact             → KYC step 1: confirm contacts + address
//	POST /kyc/liveness/start      → KYC step 2: open hosted liveness session
//	POST /kyc/liveness/complete   → KYC step 3: confirm liveness + face-match, provision wallet
//	GET  /kyc/status              → current KYC state
type CustomerKYCProfileHandler struct {
	customers *service.CustomerService
	signup    *service.SignupService
}

// NewCustomerKYCProfileHandler constructs the customer KYC profile handler.
func NewCustomerKYCProfileHandler(customers *service.CustomerService, signup *service.SignupService) *CustomerKYCProfileHandler {
	return &CustomerKYCProfileHandler{customers: customers, signup: signup}
}

// HandleGetProfile serves GET /api/v1/customers/{customer_id}/profile.
func (h *CustomerKYCProfileHandler) HandleGetProfile(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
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

	writeJSONResponse(w, http.StatusOK, map[string]any{
		"status":             "success",
		"customer":           profile,
		"kyc_status":         profile.KYCStatus,
		"dashboard_state":    profile.DashboardState,
		"wallet":             profile.Wallet,
		"wallet_provisioned": profile.Wallet != nil,
		"locked_fields":      []string{"first_name", "middle_name", "last_name", "dob", "gender"},
		"editable_fields":    []string{"active_phone", "email", "state_of_residence", "lga", "street_address"},
	})
}

// HandleUpdateProfile serves PUT /api/v1/customers/{customer_id}/profile.
// Only editable fields can change; locked identity fields are ignored.
func (h *CustomerKYCProfileHandler) HandleUpdateProfile(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut && r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	customerID := customerIDFromPath(r.URL.Path, "/api/v1/customers/")
	if customerID == "" {
		writeJSONError(w, http.StatusBadRequest, "customer_id is required")
		return
	}

	var req service.ContactDetailsRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid request payload")
		return
	}
	req.CustomerID = customerID

	profile, err := h.customers.UpdateProfile(r.Context(), req)
	if err != nil {
		if errors.Is(err, service.ErrCustomerNotFound) {
			writeJSONError(w, http.StatusNotFound, err.Error())
			return
		}
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSONResponse(w, http.StatusOK, map[string]any{"status": "success", "customer": profile})
}

// HandleConfirmContact serves POST /api/v1/customers/{customer_id}/kyc/contact (KYC step 1).
func (h *CustomerKYCProfileHandler) HandleConfirmContact(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	customerID := customerIDFromPath(r.URL.Path, "/api/v1/customers/")
	if customerID == "" {
		writeJSONError(w, http.StatusBadRequest, "customer_id is required")
		return
	}

	var req service.ContactDetailsRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid request payload")
		return
	}
	req.CustomerID = customerID

	profile, err := h.customers.ConfirmContactDetails(r.Context(), req)
	if err != nil {
		switch {
		case errors.Is(err, service.ErrCustomerNotFound):
			writeJSONError(w, http.StatusNotFound, err.Error())
		case errors.Is(err, service.ErrKYCAlreadyVerified):
			writeJSONError(w, http.StatusConflict, err.Error())
		case errors.Is(err, service.ErrInvalidContact), errors.Is(err, service.ErrInvalidCustomerID):
			writeJSONError(w, http.StatusUnprocessableEntity, err.Error())
		default:
			writeJSONError(w, http.StatusBadRequest, err.Error())
		}
		return
	}

	writeJSONResponse(w, http.StatusOK, map[string]any{
		"status":          "success",
		"message":         "Contact details confirmed. You can now start the liveness verification.",
		"next_step":       "liveness",
		"customer":        profile,
		"contact_confirmed": profile.ContactConfirmed,
	})
}

// HandleStartLiveness serves POST /api/v1/customers/{customer_id}/kyc/liveness/start (KYC step 2).
func (h *CustomerKYCProfileHandler) HandleStartLiveness(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	customerID := customerIDFromPath(r.URL.Path, "/api/v1/customers/")
	if customerID == "" {
		writeJSONError(w, http.StatusBadRequest, "customer_id is required")
		return
	}

	var req struct {
		RedirectURL string `json:"redirect_url"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)

	result, err := h.customers.StartLiveness(r.Context(), customerID, req.RedirectURL)
	if err != nil {
		switch {
		case errors.Is(err, service.ErrCustomerNotFound):
			writeJSONError(w, http.StatusNotFound, err.Error())
		case errors.Is(err, service.ErrContactRequired):
			writeJSONError(w, http.StatusPreconditionRequired, err.Error())
		case errors.Is(err, service.ErrKYCAlreadyVerified):
			writeJSONError(w, http.StatusConflict, err.Error())
		default:
			writeJSONError(w, http.StatusInternalServerError, err.Error())
		}
		return
	}

	writeJSONResponse(w, http.StatusOK, map[string]any{
		"status":             "success",
		"message":            "Hosted liveness session created. Complete it, then confirm to finish KYC.",
		"liveness_session_id": result.SessionID,
		"liveness_url":       result.URL,
		"liveness_status":    result.Status,
	})
}

// HandleCompleteKYC serves POST /api/v1/customers/{customer_id}/kyc/liveness/complete
// (also accepts .../kyc). Confirms the liveness outcome, runs the biometric
// face-match, and only then marks KYC verified and provisions the wallet.
func (h *CustomerKYCProfileHandler) HandleCompleteKYC(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	customerID := customerIDFromPath(r.URL.Path, "/api/v1/customers/")
	if customerID == "" {
		writeJSONError(w, http.StatusBadRequest, "customer_id is required")
		return
	}

	var req service.LivenessValidationRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid request payload")
		return
	}
	req.CustomerID = customerID

	result, err := h.customers.CompleteKYC(r.Context(), req)
	if err != nil {
		switch {
		case errors.Is(err, service.ErrCustomerNotFound):
			writeJSONError(w, http.StatusNotFound, err.Error())
		case errors.Is(err, service.ErrKYCAlreadyCompleted), errors.Is(err, service.ErrKYCAlreadyVerified):
			writeJSONError(w, http.StatusConflict, err.Error())
		case errors.Is(err, service.ErrKYCRejected):
			writeJSONError(w, http.StatusForbidden, err.Error())
		case errors.Is(err, service.ErrContactRequired):
			writeJSONError(w, http.StatusPreconditionRequired, err.Error())
		case errors.Is(err, service.ErrKYCNotPendingLiveness):
			writeJSONError(w, http.StatusPreconditionRequired, err.Error())
		case errors.Is(err, service.ErrLivenessFailed), errors.Is(err, service.ErrFaceMatchFailed),
			errors.Is(err, service.ErrInvalidBVN), errors.Is(err, service.ErrInvalidCustomerID):
			writeJSONError(w, http.StatusUnprocessableEntity, err.Error())
		default:
			writeJSONError(w, http.StatusBadGateway, err.Error())
		}
		return
	}

	customerRef := ""
	if p, err := h.customers.GetCustomer(customerID); err == nil {
		customerRef = p.CustomerReference
	}
	writeJSONResponse(w, http.StatusOK, map[string]any{
		"status":             "success",
		"message":            result.Message,
		"customer_id":        result.CustomerID,
		"customer_reference": customerRef,
		"kyc_status":         result.KYCStatus,
		"liveness_verified":  result.LivenessPassed,
		"face_match_score":   result.FaceMatchScore,
		"dashboard_state":    "PREVIEW",
		"wallet":             result.Wallet,
		"wallet_provisioned": result.Wallet != nil,
	})
}

// HandleGetKYCStatus serves GET /api/v1/customers/{customer_id}/kyc/status.
func (h *CustomerKYCProfileHandler) HandleGetKYCStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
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
	writeJSONResponse(w, http.StatusOK, map[string]any{
		"status":             "success",
		"customer_id":        customerID,
		"customer_reference": profile.CustomerReference,
		"kyc_status":         profile.KYCStatus,
		"contact_confirmed": profile.ContactConfirmed,
		"liveness_verified": profile.LivenessVerified,
		"dashboard_state": profile.DashboardState,
		"wallet_provisioned": profile.Wallet != nil,
		"rejection_reason": profile.KYCRejectionReason,
		"next_step":        kycNextStep(profile.KYCStatus, profile.ContactConfirmed, profile.LivenessSessionID),
	})
}

func kycNextStep(status domain.KYCStatus, contactConfirmed bool, livenessSessionID string) string {
	switch status {
	case domain.KYCStatusVerified:
		return "done"
	case domain.KYCStatusPendingLiveness:
		if livenessSessionID == "" {
			return "liveness_start"
		}
		return "liveness_complete"
	case domain.KYCStatusRejected:
		return "contact_support"
	default:
		if !contactConfirmed {
			return "contact_details"
		}
		return "liveness_start"
	}
}

func customerIDFromPath(path, prefix string) string {
	clean := strings.TrimPrefix(path, prefix)
	clean = strings.Trim(clean, "/")
	if clean == "" {
		return ""
	}
	parts := strings.Split(clean, "/")
	return strings.TrimSpace(parts[0])
}
