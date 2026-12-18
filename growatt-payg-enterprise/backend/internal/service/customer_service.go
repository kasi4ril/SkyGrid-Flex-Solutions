package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/domain"
	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/ports"
)

var (
	ErrCustomerNotFound         = errors.New("customer record not found")
	ErrKYCAlreadyCompleted      = errors.New("KYC is already verified for this customer")
	ErrInvalidBVN               = errors.New("BVN must be exactly 11 digits")
	ErrInvalidCustomerID        = errors.New("customer_id is required")
	ErrContactRequired          = errors.New("confirm your contact details before starting liveness verification")
	ErrInvalidContact           = errors.New("a valid most-active phone number and email are required")
	ErrLivenessFailed           = errors.New("liveness validation failed; a live check is required")
	ErrFaceMatchFailed          = errors.New("biometric face-match failed; the live face did not match the NIN record")
	ErrKYCAlreadyVerified       = errors.New("KYC is already verified")
	ErrKYCNotPendingLiveness    = errors.New("liveness verification has not been started for this customer")
	ErrKYCRejected              = errors.New("KYC was rejected; please contact support")
)

// ContactDetailsRequest is step 1 of the KYC wizard: the customer confirms the
// cheap, editable fields before any vendor credits are spent.
type ContactDetailsRequest struct {
	CustomerID     string `json:"customer_id"`
	ActivePhone    string `json:"active_phone"`
	Email          string `json:"email"`
	StateOfResidence string `json:"state_of_residence"`
	LGA            string `json:"lga"`
	StreetAddress  string `json:"street_address"`
}

// LivenessValidationRequest carries the evidence from the hosted liveness + the
// biometric face-match step. A KYC review cannot be approved without a passed
// liveness AND a matched face at or above the threshold.
type LivenessValidationRequest struct {
	CustomerID          string  `json:"customer_id"`
	LivenessSessionID   string  `json:"liveness_session_id"`
	LivenessVerified    bool    `json:"liveness_verified"`
	LivenessConfidence  float64 `json:"liveness_confidence_pct"`
	BVN                 string  `json:"bvn,omitempty"`
	CreditBureauScore   int     `json:"credit_bureau_score,omitempty"`
	MonthlyInflowKobo   int64   `json:"verified_monthly_inflow_kobo,omitempty"`
	ExistingDebtKobo    int64   `json:"existing_monthly_debt_kobo,omitempty"`
	ProposedInstallKobo int64   `json:"proposed_solar_installment_kobo,omitempty"`
}

// KYCResult is returned after KYC evaluation. Wallet is only non-nil once status is VERIFIED.
type KYCResult struct {
	CustomerID     string                `json:"customer_id"`
	KYCStatus      domain.KYCStatus      `json:"kyc_status"`
	LivenessPassed bool                  `json:"liveness_verified"`
	FaceMatchScore int                   `json:"face_match_score,omitempty"`
	Message        string                `json:"message"`
	Wallet         *domain.WalletAccount `json:"wallet,omitempty"`
}

// LivenessStartResult is returned when a hosted liveness session is opened.
type LivenessStartResult struct {
	SessionID string `json:"liveness_session_id"`
	URL       string `json:"liveness_url"`
	Status    string `json:"status"`
}

// CustomerService owns the customer onboarding record, the KYC wizard state
// machine and wallet provisioning. A customer is created by signup with
// KYCStatus NOT_STARTED and no wallet. The Dedicated Virtual Account (wallet)
// and the (preview) dashboard are unlocked only after KYC — contact details,
// liveness and biometric face-match — is verified.
type CustomerService struct {
	mu            sync.RWMutex
	customers     map[string]*domain.CustomerProfile
	byNINHash     map[string]string // nin_hash -> customer_id
	byUserID      map[string]string // user_id -> customer_id
	paymentEngine ports.PaymentProvider
	verifier      ports.VerificationProvider
	piiSalt       string
	now           func() time.Time
	refGen        *ReferenceGenerator
	byReference   map[string]string // customer_reference -> customer_id
}

// NewCustomerService constructs the customer/KYC service.
func NewCustomerService(paymentEngine ports.PaymentProvider, verifier ports.VerificationProvider) *CustomerService {
	return &CustomerService{
		customers:     make(map[string]*domain.CustomerProfile),
		byNINHash:     make(map[string]string),
		byUserID:      make(map[string]string),
		paymentEngine: paymentEngine,
		verifier:      verifier,
		piiSalt:       "SKYGRID_PII_SALT_2026",
		now:           func() time.Time { return time.Now().UTC() },
		refGen:        NewReferenceGenerator(),
		byReference:   make(map[string]string),
	}
}

func (s *CustomerService) hashPII(prefix, value string) string {
	return hashPIISalted(s.piiSalt, prefix, value)
}

func deriveDashboardState(p *domain.CustomerProfile) domain.DashboardDataState {
	if p.KYCStatus != domain.KYCStatusVerified {
		return domain.DashboardLocked
	}
	if p.Commissioned {
		return domain.DashboardLive
	}
	return domain.DashboardPreview
}

// CreateCustomer records a newly signed-up customer. The wallet is intentionally
// NOT provisioned here: it remains nil until KYC (with liveness) is verified.
func (s *CustomerService) CreateCustomer(_ context.Context, profile *domain.CustomerProfile) (*domain.CustomerProfile, error) {
	if profile == nil || strings.TrimSpace(profile.CustomerID) == "" {
		return nil, ErrInvalidCustomerID
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if existing, ok := s.customers[profile.CustomerID]; ok {
		return existing, nil
	}

	now := s.now()
	profile.KYCStatus = domain.KYCStatusNotStarted
	profile.LivenessVerified = false
	profile.Wallet = nil // No DVA until KYC + liveness + face-match passes.
	profile.Commissioned = false
	profile.DashboardState = deriveDashboardState(profile)
	profile.CreatedAt = now
	profile.UpdatedAt = now

	s.customers[profile.CustomerID] = profile
	if profile.NINHash != "" {
		s.byNINHash[profile.NINHash] = profile.CustomerID
	}
	if profile.UserID != "" {
		s.byUserID[profile.UserID] = profile.CustomerID
	}
	return profile, nil
}

func cloneProfile(c *domain.CustomerProfile) *domain.CustomerProfile {
	cp := *c
	if c.Wallet != nil {
		w := *c.Wallet
		cp.Wallet = &w
	}
	if c.KYCCompletedAt != nil {
		t := *c.KYCCompletedAt
		cp.KYCCompletedAt = &t
	}
	return &cp
}

// GetCustomer returns the customer record by ID.
func (s *CustomerService) GetCustomer(customerID string) (*domain.CustomerProfile, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	c, ok := s.customers[strings.TrimSpace(customerID)]
	if !ok {
		return nil, ErrCustomerNotFound
	}
	cp := cloneProfile(c)
	cp.DashboardState = deriveDashboardState(cp)
	return cp, nil
}

// GetCustomerByReference looks up a customer by their reference number
// (e.g. KN-SKG-2026-000001). Used by field engineers and maintenance teams.
func (s *CustomerService) GetCustomerByReference(ref string) (*domain.CustomerProfile, error) {
	clean := strings.ToUpper(strings.TrimSpace(ref))
	s.mu.RLock()
	defer s.mu.RUnlock()
	cid, ok := s.byReference[clean]
	if !ok {
		return nil, ErrCustomerNotFound
	}
	cp := cloneProfile(s.customers[cid])
	cp.DashboardState = deriveDashboardState(cp)
	return cp, nil
}

// GetCustomerByUserID looks up a customer record by the IAM user ID.
func (s *CustomerService) GetCustomerByUserID(userID string) (*domain.CustomerProfile, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	cid, ok := s.byUserID[strings.TrimSpace(userID)]
	if !ok {
		return nil, ErrCustomerNotFound
	}
	cp := cloneProfile(s.customers[cid])
	cp.DashboardState = deriveDashboardState(cp)
	return cp, nil
}

// ConfirmContactDetails is KYC step 1 (cheap, editable fields): most-active
// phone, email, state of residence, LGA and address. It must be completed
// before a liveness session is started, so vendor credits are never spent on
// customers who abandon at the contact form.
func (s *CustomerService) ConfirmContactDetails(_ context.Context, req ContactDetailsRequest) (*domain.CustomerProfile, error) {
	customerID := strings.TrimSpace(req.CustomerID)
	if customerID == "" {
		return nil, ErrInvalidCustomerID
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	customer, ok := s.customers[customerID]
	if !ok {
		return nil, ErrCustomerNotFound
	}
	if customer.KYCStatus == domain.KYCStatusVerified {
		return nil, ErrKYCAlreadyVerified
	}

	phone := strings.TrimSpace(req.ActivePhone)
	if phone == "" {
		phone = customer.Phone
	}
	email := strings.TrimSpace(strings.ToLower(req.Email))
	if email == "" {
		email = customer.Email
	}
	if len(normalizePhone(phone)) < 10 || !strings.Contains(email, "@") {
		return nil, ErrInvalidContact
	}

	customer.ActivePhone = phone
	customer.Email = email
	if strings.TrimSpace(req.StateOfResidence) != "" {
		customer.StateOfResidence = strings.TrimSpace(req.StateOfResidence)
	}
	if strings.TrimSpace(req.LGA) != "" {
		customer.LGA = strings.TrimSpace(req.LGA)
	}
	if strings.TrimSpace(req.StreetAddress) != "" {
		customer.StreetAddress = strings.TrimSpace(req.StreetAddress)
	}
	customer.ContactConfirmed = true
	customer.UpdatedAt = s.now()

	return cloneProfile(customer), nil
}

// StartLiveness is KYC step 2: opens a hosted liveness session with the
// verification provider. Contact details must be confirmed first.
func (s *CustomerService) StartLiveness(ctx context.Context, customerID, redirectURL string) (*LivenessStartResult, error) {
	customerID = strings.TrimSpace(customerID)
	if customerID == "" {
		return nil, ErrInvalidCustomerID
	}

	s.mu.Lock()
	customer, ok := s.customers[customerID]
	if !ok {
		s.mu.Unlock()
		return nil, ErrCustomerNotFound
	}
	if customer.KYCStatus == domain.KYCStatusVerified {
		s.mu.Unlock()
		return nil, ErrKYCAlreadyVerified
	}
	if !customer.ContactConfirmed {
		s.mu.Unlock()
		return nil, ErrContactRequired
	}
	if s.verifier == nil {
		s.mu.Unlock()
		return nil, errors.New("identity verification provider is not configured")
	}
	reference := fmt.Sprintf("%s-live-%d", customer.CustomerID, time.Now().UnixNano())
	s.mu.Unlock()

	sess, err := s.verifier.StartLiveness(ctx, reference, redirectURL)
	if err != nil {
		return nil, fmt.Errorf("failed to start liveness session: %w", err)
	}

	s.mu.Lock()
	if c, ok := s.customers[customerID]; ok {
		c.LivenessSessionID = sess.ID
		if c.KYCStatus == domain.KYCStatusNotStarted || c.KYCStatus == domain.KYCStatusRejected {
			c.KYCStatus = domain.KYCStatusPendingLiveness
		}
		c.UpdatedAt = s.now()
	}
	s.mu.Unlock()

	return &LivenessStartResult{SessionID: sess.ID, URL: sess.URL, Status: sess.Status}, nil
}

// CompleteKYC is KYC step 3: confirms the liveness session outcome, runs the
// biometric face-match against the NIN record, then (only if both pass) marks
// KYC VERIFIED and provisions the DVA wallet. Fail-closed: a liveness check
// alone is not enough without a confirmed face match at or above threshold.
func (s *CustomerService) CompleteKYC(ctx context.Context, req LivenessValidationRequest) (*KYCResult, error) {
	customerID := strings.TrimSpace(req.CustomerID)
	if customerID == "" {
		return nil, ErrInvalidCustomerID
	}

	s.mu.Lock()
	customer, ok := s.customers[customerID]
	if !ok {
		s.mu.Unlock()
		return nil, ErrCustomerNotFound
	}
	if customer.KYCStatus == domain.KYCStatusVerified && customer.Wallet != nil {
		s.mu.Unlock()
		return nil, ErrKYCAlreadyCompleted
	}
	if customer.KYCStatus == domain.KYCStatusRejected {
		s.mu.Unlock()
		return nil, ErrKYCRejected
	}
	if !customer.ContactConfirmed {
		s.mu.Unlock()
		return nil, ErrContactRequired
	}
	if s.verifier == nil {
		s.mu.Unlock()
		return nil, errors.New("identity verification provider is not configured")
	}

	sessionID := strings.TrimSpace(req.LivenessSessionID)
	if sessionID == "" {
		sessionID = customer.LivenessSessionID
	}
	if sessionID == "" {
		s.mu.Unlock()
		return nil, ErrKYCNotPendingLiveness
	}

	cleanBVN := strings.TrimSpace(req.BVN)
	if cleanBVN != "" && (len(cleanBVN) != 11 || !isAllDigits(cleanBVN)) {
		s.mu.Unlock()
		return nil, ErrInvalidBVN
	}

	// PendingNIN is held in memory only for the face-match (never serialized).
	nin := customer.PendingNIN
	fullNameCopy := customer.FullName
	firstName := customer.FirstName
	lastName := customer.LastName
	contractIDCopy := customer.ContractID
	phoneCopy := customer.Phone
	s.mu.Unlock()

	// 1. Confirm liveness outcome with the provider.
	liveness, err := s.verifier.GetLiveness(ctx, sessionID)
	if err != nil {
		return nil, fmt.Errorf("failed to confirm liveness session: %w", err)
	}
	livenessPassed := liveness.Status == "passed" && liveness.Live
	if !livenessPassed {
		s.markKYCRejected(customerID, "liveness validation was not passed")
		return nil, ErrLivenessFailed
	}

	// 2. Biometric face-match against the NIN record — only with a passed liveness.
	fm, err := s.verifier.FaceMatch(ctx, ports.FaceMatchRequest{
		CustomerID:        customerID,
		NIN:               nin,
		FirstName:         firstName,
		LastName:          lastName,
		LivenessSessionID: sessionID,
	})
	if err != nil {
		return nil, fmt.Errorf("face-match request failed: %w", err)
	}
	if !fm.LivenessPassed {
		s.markKYCRejected(customerID, "face-match did not confirm liveness")
		return nil, ErrLivenessFailed
	}
	if !fm.Matched {
		reason := fm.Reason
		if reason == "" {
			reason = "face did not match the NIN record"
		}
		s.markKYCRejected(customerID, reason)
		return nil, ErrFaceMatchFailed
	}

	// Both checks passed: KYC VERIFIED.
	now := s.now()
	s.mu.Lock()
	c, ok := s.customers[customerID]
	if !ok {
		s.mu.Unlock()
		return nil, ErrCustomerNotFound
	}
	c.KYCStatus = domain.KYCStatusVerified
	if c.CustomerReference == "" {
		stateForRef := strings.TrimSpace(c.StateOfResidence)
		if stateForRef == "" {
			stateForRef = strings.TrimSpace(c.StateRegion)
		}
		c.CustomerReference = s.refGen.Next(stateForRef)
		s.byReference[c.CustomerReference] = c.CustomerID
	}
	c.LivenessVerified = true
	c.LivenessConfidencePct = float64(liveness.Score)
	c.FaceMatchScore = fm.Score
	c.FaceMatchRef = fm.ProviderRef
	c.KYCRejectionReason = ""
	c.PendingNIN = "" // clear the raw NIN once verification is complete
	c.KYCCompletedAt = &now
	if cleanBVN != "" {
		c.BVNHash = s.hashPII("BVN", cleanBVN)
	}
	c.UpdatedAt = now
	c.DashboardState = deriveDashboardState(c)
	s.mu.Unlock()

	// Provision the DVA wallet only after KYC passes (KYC unlocks both wallet and telemetry).
	var wallet *domain.WalletAccount
	if s.paymentEngine != nil {
		dvas, err := s.paymentEngine.ProvisionDedicatedVirtualAccounts(contractIDCopy, strings.TrimSpace(fullNameCopy), phoneCopy)
		if err != nil {
			return nil, fmt.Errorf("failed to provision wallet virtual account: %w", err)
		}
		if len(dvas) > 0 {
			dva := dvas[0]
			wallet = &domain.WalletAccount{
				Provider:      string(dva.Provider),
				AccountNumber: dva.AccountNumber,
				BankName:      dva.BankName,
				AccountName:   dva.AccountName,
				ProvisionedAt: now,
			}
		}
	}
	if wallet != nil {
		s.mu.Lock()
		if c, ok := s.customers[customerID]; ok {
			c.Wallet = wallet
			c.UpdatedAt = s.now()
			c.DashboardState = deriveDashboardState(c)
		}
		s.mu.Unlock()
	}

	return &KYCResult{
		CustomerID:     customerID,
		KYCStatus:      domain.KYCStatusVerified,
		LivenessPassed: true,
		FaceMatchScore: fm.Score,
		Message:        "KYC verified with liveness and biometric face-match; wallet virtual account provisioned and dashboard unlocked.",
		Wallet:         wallet,
	}, nil
}

func (s *CustomerService) markKYCRejected(customerID, reason string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c, ok := s.customers[customerID]; ok {
		c.KYCStatus = domain.KYCStatusRejected
		c.KYCRejectionReason = reason
		c.UpdatedAt = s.now()
		c.DashboardState = deriveDashboardState(c)
	}
}

// UpdateProfile lets the customer edit the editable fields (state/LGA/address/
// active phone/email). Locked identity fields (names, DOB, gender) and KYC fields
// are never changed here.
func (s *CustomerService) UpdateProfile(_ context.Context, req ContactDetailsRequest) (*domain.CustomerProfile, error) {
	customerID := strings.TrimSpace(req.CustomerID)
	if customerID == "" {
		return nil, ErrInvalidCustomerID
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	customer, ok := s.customers[customerID]
	if !ok {
		return nil, ErrCustomerNotFound
	}
	if p := strings.TrimSpace(req.ActivePhone); p != "" {
		customer.ActivePhone = p
	}
	if e := strings.TrimSpace(strings.ToLower(req.Email)); e != "" && strings.Contains(e, "@") {
		customer.Email = e
	}
	if st := strings.TrimSpace(req.StateOfResidence); st != "" {
		customer.StateOfResidence = st
		// Keep the legacy field in sync for sizing/installation consumers.
		customer.StateRegion = st
	}
	if l := strings.TrimSpace(req.LGA); l != "" {
		customer.LGA = l
	}
	if a := strings.TrimSpace(req.StreetAddress); a != "" {
		customer.StreetAddress = a
	}
	customer.UpdatedAt = s.now()
	return cloneProfile(customer), nil
}

// MarkCommissioned flips the customer's dashboard from PREVIEW to LIVE after the
// field engineer commissions the device (installation step 14).
func (s *CustomerService) MarkCommissioned(customerID, deviceID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c, ok := s.customers[strings.TrimSpace(customerID)]; ok {
		c.Commissioned = true
		if strings.TrimSpace(deviceID) != "" {
			c.DeviceID = deviceID
		}
		c.UpdatedAt = s.now()
		c.DashboardState = deriveDashboardState(c)
	}
}

func isAllDigits(s string) bool {
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return s != ""
}

// hashPIISalted hashes PII (NIN/BVN) so it is never stored in plaintext.
func hashPIISalted(salt, prefix, value string) string {
	sum := sha256.Sum256([]byte(salt + ":" + prefix + ":" + value))
	return hex.EncodeToString(sum[:])
}
