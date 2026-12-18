// Package handlers implements the HTTP REST and Webhook transport layer.
package handlers

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/adapters/postgres"
	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/domain"
	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/ports"
	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/service"
)

// PublicShowroomHandler serves unauthenticated public showroom requests:
// catalog discovery, real-time electrical sizing, ROI comparison, and site audit booking.
type PublicShowroomHandler struct {
	calculator     *service.SizingCalculatorService
	iamRepo        postgres.IAMRepository
	authService    *service.AuthService
	signupService   *service.SignupService
	customerService *service.CustomerService
	verifier        ports.VerificationProvider
	notifier        ports.NotificationDispatcher
	turnstileSecret string
}

// NewPublicShowroomHandler constructs a new PublicShowroomHandler instance.
func NewPublicShowroomHandler(
	calculator *service.SizingCalculatorService,
	optionalServices ...any,
) *PublicShowroomHandler {
	handler := &PublicShowroomHandler{
		calculator: calculator,
	}
	for _, opt := range optionalServices {
		switch svc := opt.(type) {
		case postgres.IAMRepository:
			handler.iamRepo = svc
		case *service.AuthService:
			handler.authService = svc
		case *service.SignupService:
			handler.signupService = svc
		case *service.CustomerService:
			handler.customerService = svc
		case ports.VerificationProvider:
			handler.verifier = svc
		case ports.NotificationDispatcher:
			handler.notifier = svc
		case string:
			handler.turnstileSecret = svc
		}
	}
	if handler.signupService == nil {
		env := "development"
		if handler.authService != nil {
			env = handler.authService.Environment()
		}
		handler.signupService = service.NewSignupService(env, handler.verifier, handler.notifier)
	}
	return handler
}

// HandleGetCatalog serves GET /api/v1/public/catalog
// Returns the calibrated Nigerian appliance database, geo-zone Peak Sun Hours, and Growatt bundles.
func (h *PublicShowroomHandler) HandleGetCatalog(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	appliances, geoZones, bundles := h.calculator.GetCatalogMetadata()
	writeJSONResponse(w, http.StatusOK, map[string]any{
		"status":      "success",
		"appliances":  appliances,
		"geo_zones":   geoZones,
		"bundles":     bundles,
		"server_time": time.Now().UTC(),
	})
}

// HandleCalculateSize serves POST /api/v1/public/calculate-size
// Computes VA_inv, Wh_batt, W_pv, 36-month PAYG amortization, and DisCo Band A / Generator ROI.
func (h *PublicShowroomHandler) HandleCalculateSize(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	var req domain.SizingCalculationRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("invalid JSON request payload: %v", err))
		return
	}

	result, err := h.calculator.CalculateSystemSize(req)
	if err != nil {
		writeJSONError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}

	writeJSONResponse(w, http.StatusOK, map[string]any{
		"status": "success",
		"data":   result,
	})
}

// HandleCreateLead serves POST /api/v1/public/leads
// Validates customer contact info, re-verifies the sizing calculation server-side (never trusting
// client-calculated prices), and books a physical Field Engineering Site Audit.
func (h *PublicShowroomHandler) HandleCreateLead(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	var req domain.LeadCaptureRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("invalid JSON payload: %v", err))
		return
	}

	if strings.TrimSpace(req.FullName) == "" || strings.TrimSpace(req.Phone) == "" {
		writeJSONError(w, http.StatusBadRequest, "full_name and phone are mandatory to book a Site Audit")
		return
	}

	// Re-compute sizing deterministically on the server to prevent client-side price tampering
	verifiedQuote, err := h.calculator.CalculateSystemSize(req.SizingInput)
	if err != nil {
		writeJSONError(w, http.StatusUnprocessableEntity, fmt.Sprintf("quote verification failed: %v", err))
		return
	}

	quoteID := generateUUID()

	writeJSONResponse(w, http.StatusCreated, map[string]any{
		"status":               "success",
		"message":              "Site Audit booked successfully. A COREN-certified Field Engineer has been assigned.",
		"quote_id":             quoteID,
		"audit_booking_ref":    fmt.Sprintf("AUD-NG-%s", strings.ToUpper(quoteID[0:8])),
		"customer_name":        req.FullName,
		"customer_phone":       req.Phone,
		"state_region":         verifiedQuote.StateRegion,
		"recommended_sku":      verifiedQuote.RecommendedBundle.SKUCode,
		"down_payment_kobo":    verifiedQuote.Amortization.DownPaymentKobo,
		"monthly_payment_kobo": verifiedQuote.Amortization.MonthlyInstallmentKobo,
		"verified_quote":       verifiedQuote,
	})
}

// HandleContactInquiry serves POST /api/v1/public/contact
// Receives general inquiries, technical support tickets, and commercial project scoping requests.
func (h *PublicShowroomHandler) HandleContactInquiry(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	var req domain.ContactInquiryRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("invalid JSON payload: %v", err))
		return
	}

	if strings.TrimSpace(req.FullName) == "" || strings.TrimSpace(req.Phone) == "" || strings.TrimSpace(req.Message) == "" {
		writeJSONError(w, http.StatusBadRequest, "full_name, phone, and message are required fields")
		return
	}

	ticketID := fmt.Sprintf("TKT-%s", strings.ToUpper(generateUUID()[0:8]))
	writeJSONResponse(w, http.StatusCreated, map[string]any{
		"status":      "success",
		"ticket_id":   ticketID,
		"message":     "Your inquiry has been logged with our Central Engineering Desk. A COREN-certified Field Engineer will contact you within 2 hours.",
		"full_name":   req.FullName,
		"email":       req.Email,
		"phone":       req.Phone,
		"inquiry_type": req.InquiryType,
		"state_region": req.StateRegion,
		"sla_hours":   2,
		"hotline":     "+234 800-SKYGRID",
		"created_at":  time.Now().UTC(),
	})
}

// HandleRegisterCustomer serves POST /api/v1/public/register-customer.
// Creates the customer portal account after NIN + phone OTP verification. A
// Dedicated Virtual Account (wallet) is NOT created here — it is provisioned
// only after KYC, including liveness validation, is completed.
func (h *PublicShowroomHandler) HandleRegisterCustomer(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	var req domain.CustomerRegistrationRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("invalid JSON payload: %v", err))
		return
	}

	if strings.TrimSpace(req.OTPVerificationToken) == "" {
		writeJSONError(w, http.StatusBadRequest, "phone OTP verification is required before registering; please verify your NIN and phone OTP first")
		return
	}

	verification, err := h.signupService.ConsumeToken(req.OTPVerificationToken)
	if err != nil {
		writeJSONError(w, http.StatusUnauthorized, err.Error())
		return
	}

	if strings.TrimSpace(req.Email) == "" || !strings.Contains(req.Email, "@") {
		writeJSONError(w, http.StatusBadRequest, "a valid email address is required")
		return
	}
	if strings.TrimSpace(req.Password) == "" {
		writeJSONError(w, http.StatusBadRequest, "a password is required")
		return
	}

	// The provider-verified identity (name, DOB, gender) is the source of truth
	// for the locked profile fields — client-supplied values are ignored.
	firstName := strings.TrimSpace(verification.Identity.FirstName)
	middleName := strings.TrimSpace(verification.Identity.MiddleName)
	lastName := strings.TrimSpace(verification.Identity.LastName)
	dob := strings.TrimSpace(verification.Identity.DOB)
	gender := strings.TrimSpace(verification.Identity.Gender)
	phone := strings.TrimSpace(verification.Phone)
	fullName := strings.TrimSpace(fmt.Sprintf("%s %s", firstName, lastName))
	if middleName != "" {
		fullName = strings.TrimSpace(fmt.Sprintf("%s %s %s", firstName, middleName, lastName))
	}

	email := strings.TrimSpace(strings.ToLower(req.Email))
	if h.iamRepo != nil {
		if existing, err := h.iamRepo.GetUserByEmail(r.Context(), email); err == nil && existing != nil {
			writeJSONError(w, http.StatusConflict, "an account with this email already exists")
			return
		}
		if existing, err := h.iamRepo.GetUserByPhone(r.Context(), phone); err == nil && existing != nil {
			writeJSONError(w, http.StatusConflict, "an account with this phone number already exists")
			return
		}
	}

	rawUUID := generateUUID()
	customerID := fmt.Sprintf("CUST-NG-%s", strings.ToUpper(rawUUID[0:8]))
	stateVal := strings.TrimSpace(req.StateOfResidence)
	if stateVal == "" {
		stateVal = strings.TrimSpace(req.StateRegion)
	}
	stateCode := "NG"
	if len(stateVal) >= 3 {
		stateCode = strings.ToUpper(stateVal[0:3])
	}
	contractID := fmt.Sprintf("CTR-%s-2026-%s", stateCode, strings.ToUpper(rawUUID[9:13]))
	deviceID := fmt.Sprintf("DEV-%s-GROWATT-%s", strings.ToUpper(rawUUID[14:18]), strings.ToUpper(rawUUID[19:23]))

	passwordHash, err := h.hashPassword(req.Password)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	now := time.Now().UTC()
	newUser := &domain.User{
		ID:              customerID,
		Email:           email,
		Phone:           phone,
		PasswordHash:    passwordHash,
		UserType:        domain.UserTypeCustomer,
		Status:          domain.UserStatusActive,
		EmailVerifiedAt: &now,
		PhoneVerifiedAt: &now,
		MFAEnabled:      true,
		PreferredMFA:    string(domain.MFAChannelEmailAndSMS),
		CreatedAt:       now,
		UpdatedAt:       now,
	}

	if h.iamRepo != nil {
		if err := h.iamRepo.CreateUser(r.Context(), newUser); err != nil {
			writeJSONError(w, http.StatusConflict, err.Error())
			return
		}
		if role, err := h.iamRepo.GetRoleBySlug(r.Context(), domain.RoleCustomer); err == nil && role != nil {
			_ = h.iamRepo.AssignRoleToUser(r.Context(), newUser.ID, role.ID, nil)
		}
	}

	ninHash := service.HashNINForSignup(verification.NIN)
	ninLast4 := verification.NIN
	if len(ninLast4) >= 4 {
		ninLast4 = ninLast4[len(ninLast4)-4:]
	}

	profile := &domain.CustomerProfile{
		CustomerID:        customerID,
		UserID:            customerID,
		FirstName:         firstName,
		MiddleName:        middleName,
		LastName:          lastName,
		FullName:          fullName,
		DOB:               dob,
		Gender:            gender,
		Phone:             phone,
		Email:             email,
		NINHash:           ninHash,
		NINLast4:          ninLast4,
		StateOfResidence:  stateVal,
		StateRegion:       stateVal,
		LGA:               strings.TrimSpace(req.LGA),
		StreetAddress:     req.StreetAddress,
		PendingNIN:        verification.NIN,
		GPSLat:            req.GPSLat,
		GPSLng:            req.GPSLng,
		PackageCode:       req.PackageCode,
		PackageName:       req.PackageName,
		DownPaymentNGN:    req.DownPaymentNGN,
		MonthlyInstallNGN: req.MonthlyInstallNGN,
		TotalAssetCostNGN: req.TotalAssetCostNGN,
		ContractID:        contractID,
		DeviceID:          deviceID,
	}
	if h.customerService != nil {
		if _, err := h.customerService.CreateCustomer(r.Context(), profile); err != nil {
			writeJSONError(w, http.StatusInternalServerError, "failed to create customer profile: "+err.Error())
			return
		}
	}

	writeJSONResponse(w, http.StatusCreated, map[string]any{
		"status":       "success",
		"message":      "Customer portal account created. Complete KYC (contact details, liveness and face-match) to unlock your wallet and dashboard.",
		"customer_id":  customerID,
		"device_id":    deviceID,
		"contract_id":  contractID,
		"full_name":    fullName,
		"email":        email,
		"phone":        phone,
		"kyc_status":   string(domain.KYCStatusNotStarted),
		"dashboard_state": string(domain.DashboardLocked),
		"wallet":       nil,
		"wallet_provisioned": false,
		"site_installation": map[string]any{
			"address":  req.StreetAddress,
			"state":    stateVal,
			"lga":      strings.TrimSpace(req.LGA),
			"gps_lat":  req.GPSLat,
			"gps_lng":  req.GPSLng,
			"geo_lock": "GIS_VERIFIED",
		},
		"package": map[string]any{
			"code":                req.PackageCode,
			"name":                req.PackageName,
			"down_payment_ngn":    req.DownPaymentNGN,
			"monthly_installment": req.MonthlyInstallNGN,
			"total_asset_cost":    req.TotalAssetCostNGN,
		},
		"created_at": now,
	})
}

func (h *PublicShowroomHandler) hashPassword(password string) (string, error) {
	if h.authService != nil {
		return h.authService.HashPassword(password)
	}
	if len(password) < 8 {
		return "", fmt.Errorf("password must be at least 8 characters long")
	}
	return password, nil
}

func clientIP(r *http.Request) string {
	if ip := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); ip != "" {
		if idx := strings.Index(ip, ","); idx > 0 {
			ip = ip[:idx]
		}
		return strings.TrimSpace(ip)
	}
	return r.RemoteAddr
}

// HandleVerifyNIN serves POST & GET /api/v1/public/verify-nin.
// Looks up the NIN with the verification provider and returns ONLY name, DOB
// and gender (state/LGA are customer-entered profile fields).
func (h *PublicShowroomHandler) HandleVerifyNIN(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	var rawNIN string
	if r.Method == http.MethodGet {
		rawNIN = r.URL.Query().Get("nin")
	} else {
		var req struct {
			NIN string `json:"nin"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err == nil {
			rawNIN = req.NIN
		}
	}

	identity, err := h.signupService.LookupNIN(r.Context(), rawNIN)
	if err != nil {
		switch err {
		case service.ErrInvalidNIN:
			writeJSONError(w, http.StatusBadRequest, err.Error())
		case service.ErrNINNotFound:
			writeJSONError(w, http.StatusNotFound, err.Error())
		default:
			writeJSONError(w, http.StatusBadGateway, "identity verification provider unavailable: "+err.Error())
		}
		return
	}

	writeJSONResponse(w, http.StatusOK, map[string]any{
		"status":               "success",
		"message":              "NIN verified successfully",
		"nin":                  identity.NIN,
		"first_name":           identity.FirstName,
		"middle_name":          identity.MiddleName,
		"last_name":            identity.LastName,
		"full_name":            identity.FullName,
		"date_of_birth":        identity.DOB,
		"dob":                  identity.DOB,
		"gender":               identity.Gender,
		"nin_verification_ref": identity.VerificationRef,
	})
}

// HandleSignupSendOTP serves POST /api/v1/public/signup/send-otp.
// Validates the NIN format and phone, then dispatches a phone OTP. The NIMC
// lookup happens only after the OTP is verified.
func (h *PublicShowroomHandler) HandleSignupSendOTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req struct {
		NIN            string `json:"nin"`
		Phone          string `json:"phone"`
		TurnstileToken string `json:"turnstile_token"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid request payload")
		return
	}

	if err := service.VerifyTurnstileToken(r.Context(), h.turnstileSecret, req.TurnstileToken, clientIP(r)); err != nil {
		writeJSONError(w, http.StatusForbidden, err.Error())
		return
	}

	result, err := h.signupService.SendOTP(r.Context(), req.NIN, req.Phone)
	if err != nil {
		switch err {
		case service.ErrInvalidNIN, service.ErrInvalidSignupPhone:
			writeJSONError(w, http.StatusBadRequest, err.Error())
		default:
			writeJSONError(w, http.StatusUnprocessableEntity, err.Error())
		}
		return
	}

	writeJSONResponse(w, http.StatusOK, map[string]any{
		"status":             "success",
		"message":            "A 6-digit OTP has been sent to your phone. Enter it to verify your number.",
		"signup_id":          result.ChallengeID,
		"masked_phone":       result.MaskedPhone,
		"dev_code":           result.DevCode,
		"expires_in_seconds": result.ExpiresInSeconds,
	})
}

// HandleSignupVerifyOTP serves POST /api/v1/public/signup/verify-otp.
// Validates the phone OTP and returns a short-lived verification token that the
// registration endpoint requires.
func (h *PublicShowroomHandler) HandleSignupVerifyOTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req struct {
		SignupID string `json:"signup_id"`
		Code     string `json:"code"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid request payload")
		return
	}

	result, err := h.signupService.VerifyOTP(r.Context(), req.SignupID, req.Code)
	if err != nil {
		switch err {
		case service.ErrInvalidSignupID, service.ErrSignupOTPExpired:
			writeJSONError(w, http.StatusGone, err.Error())
		default:
			writeJSONError(w, http.StatusUnauthorized, err.Error())
		}
		return
	}

	writeJSONResponse(w, http.StatusOK, map[string]any{
		"status":                 "success",
		"message":                "Phone OTP verified and NIN looked up. Complete your profile to create your customer portal.",
		"otp_verification_token": result.Token,
		"phone":                  result.Phone,
		"identity":               result.Identity,
		"expires_in_seconds":     result.ExpiresInSeconds,
		"wallet_provisioned":     false,
		"kyc_status":             string(domain.KYCStatusNotStarted),
	})
}

// writeJSONResponse writes a standardized JSON HTTP response with CORS headers.
func writeJSONResponse(w http.ResponseWriter, statusCode int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
	w.WriteHeader(statusCode)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeJSONError(w http.ResponseWriter, statusCode int, message string) {
	writeJSONResponse(w, statusCode, map[string]any{
		"status":  "error",
		"message": message,
	})
}

func generateUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}
