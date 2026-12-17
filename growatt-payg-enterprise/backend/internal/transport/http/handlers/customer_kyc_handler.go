// Package handlers implements the HTTP REST and Webhook transport layer.
package handlers

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/service"
)

// CustomerKYCProfileHandler exposes customer onboarding profile, KYC status and
// the KYC completion endpoint (NIN + BVN + liveness validation). The wallet
// virtual account is only provisioned after CompleteKYC succeeds.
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
		"wallet":             profile.Wallet,
		"wallet_provisioned": profile.Wallet != nil,
	})
}

// HandleCompleteKYC serves POST /api/v1/customers/{customer_id}/kyc.
// Requires a passed liveness validation. Only on success is the wallet DVA created.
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
		case errors.Is(err, service.ErrKYCAlreadyCompleted):
			writeJSONError(w, http.StatusConflict, err.Error())
		case errors.Is(err, service.ErrInvalidLiveness), errors.Is(err, service.ErrLivenessFailed),
			errors.Is(err, service.ErrInvalidBVN), errors.Is(err, service.ErrInvalidCustomerID):
			writeJSONError(w, http.StatusUnprocessableEntity, err.Error())
		default:
			writeJSONError(w, http.StatusInternalServerError, err.Error())
		}
		return
	}

	writeJSONResponse(w, http.StatusOK, map[string]any{
		"status":             "success",
		"message":            result.Message,
		"customer_id":        result.CustomerID,
		"kyc_status":         result.KYCStatus,
		"liveness_verified":  result.LivenessPassed,
		"wallet":             result.Wallet,
		"wallet_provisioned": result.Wallet != nil,
	})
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
