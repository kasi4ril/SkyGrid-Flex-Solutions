package domain

import "time"

// KYCStatus tracks the identity/liveness verification lifecycle for a customer.
type KYCStatus string

const (
	KYCStatusNotStarted      KYCStatus = "NOT_STARTED"
	KYCStatusPendingLiveness KYCStatus = "PENDING_LIVENESS"
	KYCStatusVerified        KYCStatus = "VERIFIED"
	KYCStatusRejected        KYCStatus = "REJECTED"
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
type CustomerProfile struct {
	CustomerID   string `json:"customer_id"`
	UserID       string `json:"user_id"`
	FirstName    string `json:"first_name"`
	MiddleName   string `json:"middle_name,omitempty"`
	LastName     string `json:"last_name"`
	FullName     string `json:"full_name"`
	DOB          string `json:"dob,omitempty"`
	Gender       string `json:"gender,omitempty"`
	Phone        string `json:"phone"`
	Email        string `json:"email"`
	NINHash      string `json:"nin_hash"`
	NINLast4     string `json:"nin_last4"`
	BVNHash      string `json:"bvn_hash,omitempty"`

	StateRegion   string  `json:"state_region,omitempty"`
	StreetAddress string  `json:"street_address,omitempty"`
	GPSLat        float64 `json:"gps_lat,omitempty"`
	GPSLng        float64 `json:"gps_lng,omitempty"`

	PackageCode       string `json:"package_code,omitempty"`
	PackageName       string `json:"package_name,omitempty"`
	DownPaymentNGN    string `json:"down_payment_ngn,omitempty"`
	MonthlyInstallNGN string `json:"monthly_installment_ngn,omitempty"`
	TotalAssetCostNGN string `json:"total_asset_cost_ngn,omitempty"`

	ContractID string `json:"contract_id"`
	DeviceID   string `json:"device_id"`

	KYCStatus            KYCStatus `json:"kyc_status"`
	LivenessVerified     bool      `json:"liveness_verified"`
	LivenessConfidencePct float64  `json:"liveness_confidence_pct,omitempty"`
	KYCCompletedAt       *time.Time `json:"kyc_completed_at,omitempty"`

	// Wallet is nil until KYC (with liveness) is verified.
	Wallet *WalletAccount `json:"wallet,omitempty"`

	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}
