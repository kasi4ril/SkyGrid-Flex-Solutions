package domain

import "time"

// KYCStatus tracks the identity/liveness verification lifecycle for a customer.
type KYCStatus string

const (
	KYCStatusNotStarted      KYCStatus = "NOT_STARTED"
	KYCStatusPendingLiveness KYCStatus = "PENDING_LIVENESS"
	KYCStatusPendingReview   KYCStatus = "PENDING_REVIEW"
	KYCStatusVerified        KYCStatus = "VERIFIED"
	KYCStatusRejected        KYCStatus = "REJECTED"
)

// DashboardDataState describes what the customer dashboard shows.
//
//	LOCKED  — signed up, KYC not verified: no telemetry, no wallet
//	PREVIEW — KYC verified, device not commissioned: projected package numbers, clearly labeled not live
//	LIVE    — device commissioned: real telemetry
type DashboardDataState string

const (
	DashboardLocked  DashboardDataState = "LOCKED"
	DashboardPreview DashboardDataState = "PREVIEW"
	DashboardLive    DashboardDataState = "LIVE"
)

// WalletAccount is the customer's Dedicated Virtual Account (DVA). It is only
// provisioned after KYC — including a liveness validation — is approved.
type WalletAccount struct {
	Provider      string    `json:"provider"`
	AccountNumber string    `json:"account_number"`
	BankName      string    `json:"bank_name"`
	AccountName   string    `json:"account_name"`
	ProvisionedAt time.Time `json:"provisioned_at"`
}

// CustomerProfile is the onboarding record created when a new customer signs
// up with a verified NIN and phone OTP. At creation Wallet is nil and
// KYCStatus is NOT_STARTED: no virtual account exists until KYC completes.
//
// Identity fields (names, DOB, gender) are locked from the verification
// provider. State of residence, LGA, address, email and active phone are
// customer-editable profile fields.
type CustomerProfile struct {
	CustomerID string `json:"customer_id"`
	UserID     string `json:"user_id"`
	// CustomerReference is the customer-facing/field-facing unique number issued
	// at KYC VERIFIED, e.g. KN-SKG-2026-000001 (state code + year + sequence).
	CustomerReference string `json:"customer_reference,omitempty"`

	// Locked from the verification provider (Bytid): name, DOB, gender.
	FirstName  string `json:"first_name"`
	MiddleName string `json:"middle_name,omitempty"`
	LastName   string `json:"last_name"`
	FullName   string `json:"full_name"`
	DOB        string `json:"dob,omitempty"`
	Gender     string `json:"gender,omitempty"`

	// Editable profile fields (state/LGA are customer-entered by design).
	Phone            string `json:"phone"`
	ActivePhone      string `json:"active_phone,omitempty"`
	Email            string `json:"email"`
	StateOfResidence string `json:"state_of_residence,omitempty"`
	StateRegion      string `json:"state_region,omitempty"` // alias kept for sizing/installation consumers
	LGA              string `json:"lga,omitempty"`
	StreetAddress    string `json:"street_address,omitempty"`
	GPSLat           float64 `json:"gps_lat,omitempty"`
	GPSLng           float64 `json:"gps_lng,omitempty"`

	NINHash  string `json:"nin_hash"`
	NINLast4 string `json:"nin_last4"`
	// PendingNIN is held in memory only for the KYC face-match and is never
	// serialized or logged; it is cleared once KYC is verified.
	PendingNIN string `json:"-"`
	BVNHash  string `json:"bvn_hash,omitempty"`

	// Package is the customer's proposal at signup. The installation form
	// (field engineer) is the authoritative source once filled.
	PackageCode       string `json:"package_code,omitempty"`
	PackageName       string `json:"package_name,omitempty"`
	DownPaymentNGN    string `json:"down_payment_ngn,omitempty"`
	MonthlyInstallNGN string `json:"monthly_installment_ngn,omitempty"`
	TotalAssetCostNGN string `json:"total_asset_cost_ngn,omitempty"`

	ContractID string `json:"contract_id"`
	DeviceID   string `json:"device_id"`

	KYCStatus             KYCStatus `json:"kyc_status"`
	ContactConfirmed      bool      `json:"contact_confirmed"`
	LivenessVerified      bool      `json:"liveness_verified"`
	LivenessSessionID     string    `json:"liveness_session_id,omitempty"`
	LivenessConfidencePct float64   `json:"liveness_confidence_pct,omitempty"`
	FaceMatchScore        int       `json:"face_match_score,omitempty"`
	FaceMatchRef          string    `json:"face_match_ref,omitempty"`
	KYCRejectionReason    string    `json:"kyc_rejection_reason,omitempty"`
	KYCCompletedAt        *time.Time `json:"kyc_completed_at,omitempty"`

	// DashboardState is derived: LOCKED / PREVIEW (KYC ok, not commissioned) / LIVE.
	DashboardState DashboardDataState `json:"dashboard_state"`
	Commissioned   bool               `json:"commissioned"`

	// Wallet is nil until KYC (with liveness) is verified.
	Wallet *WalletAccount `json:"wallet,omitempty"`

	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}
