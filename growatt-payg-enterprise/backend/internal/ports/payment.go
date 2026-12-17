package ports

import (
	"encoding/json"
	"time"
)

// Provider identifies the Nigerian payment rail processing a transaction.
type Provider string

const (
	ProviderPaystack         Provider = "PAYSTACK"
	ProviderMoniepoint       Provider = "MONIEPOINT"
	ProviderOPay             Provider = "OPAY"
	ProviderNIBSSDirectDebit Provider = "NIBSS_DIRECT_DEBIT"
)

// DedicatedVirtualAccount represents a permanent bank account number assigned
// to a specific PAYG solar contract for frictionless bank transfer top-ups.
type DedicatedVirtualAccount struct {
	ContractID           string    `json:"contract_id"`
	Provider             Provider  `json:"provider"`
	AccountNumber        string    `json:"account_number"`
	AccountName          string    `json:"account_name"`
	BankName             string    `json:"bank_name"`
	ProviderCustomerCode string    `json:"provider_customer_code"`
	CreatedAt            time.Time `json:"created_at"`
}

// NormalizedWebhookEvent is the canonical, provider-agnostic payment event passed
// to the idempotent ledger after cryptographic signature verification.
type NormalizedWebhookEvent struct {
	Provider         Provider        `json:"provider"`
	IdempotencyTxRef string          `json:"idempotency_tx_ref"`
	ContractID       string          `json:"contract_id"`
	VirtualAcctNo    string          `json:"virtual_account_number"`
	AmountKobo       int64           `json:"amount_kobo"`
	Currency         string          `json:"currency"`
	Channel          string          `json:"channel"` // DEDICATED_NUBAN, DIRECT_DEBIT, USSD, CARD
	PaidAt           time.Time       `json:"paid_at"`
	RawPayload       json.RawMessage `json:"raw_payload"`
}

// GatewaySecrets holds the HMAC signing secrets for each integrated payment rail.
type GatewaySecrets struct {
	PaystackSecretKey   string
	MoniepointSecretKey string
	OPaySecretKey       string
}

// PaymentProvider isolates Nigerian payment gateways (Paystack, Moniepoint, OPay).
type PaymentProvider interface {
	ProvisionDedicatedVirtualAccounts(contractID, customerName, customerPhone string) ([]DedicatedVirtualAccount, error)
	VerifyAndNormalizeWebhook(provider Provider, signatureHeader string, rawBody []byte) (*NormalizedWebhookEvent, error)
}
