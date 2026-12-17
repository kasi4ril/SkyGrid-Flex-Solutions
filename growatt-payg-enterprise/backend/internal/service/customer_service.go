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
	ErrInvalidLiveness          = errors.New("liveness validation is required to complete KYC")
	ErrLivenessFailed           = errors.New("liveness validation failed; a live face match is required")
	ErrInvalidKYCIdentity       = errors.New("NIN on record does not match the submitted identity")
	ErrWalletAlreadyProvisioned = errors.New("wallet virtual account is already provisioned")
)

// LivenessValidationRequest carries the evidence from a hosted liveness / selfie
// capture step. A KYC review cannot be approved without LivenessVerified == true
// and a confidence score at or above the anti-spoofing threshold.
type LivenessValidationRequest struct {
	CustomerID          string  `json:"customer_id"`
	BVN                 string  `json:"bvn,omitempty"`
	LivenessVerified    bool    `json:"liveness_verified"`
	LivenessConfidence  float64 `json:"liveness_confidence_pct"`
	LivenessVideoRef    string  `json:"liveness_video_ref,omitempty"`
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
	Message        string                `json:"message"`
	Wallet         *domain.WalletAccount `json:"wallet,omitempty"`
}

// CustomerService owns the customer onboarding record, KYC gating, and wallet
// provisioning. A customer is created by signup with KYCStatus NOT_STARTED and
// no wallet. The Dedicated Virtual Account (wallet) is provisioned only after
// KYC — including liveness validation — is verified.
type CustomerService struct {
	mu            sync.RWMutex
	customers     map[string]*domain.CustomerProfile
	byNINHash     map[string]string // nin_hash -> customer_id
	byUserID      map[string]string // user_id -> customer_id
	paymentEngine ports.PaymentProvider
	piiSalt       string
}

// NewCustomerService constructs the customer/KYC service.
func NewCustomerService(paymentEngine ports.PaymentProvider) *CustomerService {
	return &CustomerService{
		customers:     make(map[string]*domain.CustomerProfile),
		byNINHash:     make(map[string]string),
		byUserID:      make(map[string]string),
		paymentEngine: paymentEngine,
		piiSalt:       "SKYGRID_PII_SALT_2026",
	}
}

func (s *CustomerService) hashPII(prefix, value string) string {
	return hashPIISalted(s.piiSalt, prefix, value)
}

// CreateCustomer records a newly signed-up customer. The wallet is intentionally
// NOT provisioned here: it remains nil until KYC (with liveness) is verified.
func (s *CustomerService) CreateCustomer(ctx context.Context, profile *domain.CustomerProfile) (*domain.CustomerProfile, error) {
	if profile == nil || strings.TrimSpace(profile.CustomerID) == "" {
		return nil, ErrInvalidCustomerID
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if existing, ok := s.customers[profile.CustomerID]; ok {
		return existing, nil
	}

	now := time.Now().UTC()
	profile.KYCStatus = domain.KYCStatusNotStarted
	profile.LivenessVerified = false
	profile.Wallet = nil // No DVA until KYC + liveness passes.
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

// GetCustomer returns the customer record by ID.
func (s *CustomerService) GetCustomer(customerID string) (*domain.CustomerProfile, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	c, ok := s.customers[strings.TrimSpace(customerID)]
	if !ok {
		return nil, ErrCustomerNotFound
	}
	cp := *c
	if c.Wallet != nil {
		w := *c.Wallet
		cp.Wallet = &w
	}
	return &cp, nil
}

// GetCustomerByUserID looks up a customer record by the IAM user ID.
func (s *CustomerService) GetCustomerByUserID(userID string) (*domain.CustomerProfile, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	cid, ok := s.byUserID[strings.TrimSpace(userID)]
	if !ok {
		return nil, ErrCustomerNotFound
	}
	c := s.customers[cid]
	cp := *c
	if c.Wallet != nil {
		w := *c.Wallet
		cp.Wallet = &w
	}
	return &cp, nil
}

// CompleteKYC validates the liveness evidence and BVN, then (on success) marks
// KYC VERIFIED and provisions the customer's DVA wallet. Fail-closed: without a
// passed liveness check the customer stays NOT_STARTED and receives no wallet.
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

	cleanBVN := strings.TrimSpace(req.BVN)
	if cleanBVN != "" && (len(cleanBVN) != 11 || !isAllDigits(cleanBVN)) {
		s.mu.Unlock()
		return nil, ErrInvalidBVN
	}

	if !req.LivenessVerified {
		s.mu.Unlock()
		return nil, ErrInvalidLiveness
	}
	if req.LivenessConfidence < 90.0 {
		s.mu.Unlock()
		return nil, ErrLivenessFailed
	}

	now := time.Now().UTC()
	customer.KYCStatus = domain.KYCStatusVerified
	customer.LivenessVerified = true
	customer.LivenessConfidencePct = req.LivenessConfidence
	customer.KYCCompletedAt = &now
	if cleanBVN != "" {
		customer.BVNHash = s.hashPII("BVN", cleanBVN)
	}
	customer.UpdatedAt = now

	accountNameCopy := strings.TrimSpace(customer.FullName)
	contractIDCopy := customer.ContractID
	s.mu.Unlock()

	// Provision the DVA wallet only after KYC passes.
	var wallet *domain.WalletAccount
	if s.paymentEngine != nil {
		dvas, err := s.paymentEngine.ProvisionDedicatedVirtualAccounts(contractIDCopy, accountNameCopy, customer.Phone)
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
	if wallet == nil {
		return nil, errors.New("no payment provider available to provision wallet virtual account")
	}

	s.mu.Lock()
	customer.Wallet = wallet
	s.mu.Unlock()

	return &KYCResult{
		CustomerID:     customer.CustomerID,
		KYCStatus:      domain.KYCStatusVerified,
		LivenessPassed: true,
		Message:        "KYC verified with liveness confirmation; wallet virtual account provisioned.",
		Wallet:         wallet,
	}, nil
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
