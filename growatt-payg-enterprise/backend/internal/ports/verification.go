package ports

import (
	"context"
	"errors"
)

var (
	// ErrIdentityNotFound is returned when a NIN is not found in the NIMC registry.
	ErrIdentityNotFound = errors.New("NIN record not found in the NIMC National Identity Database. Please check your 11-digit NIN and try again")
	// ErrInvalidNINFormat is returned when a NIN is not exactly 11 digits.
	ErrInvalidNINFormat = errors.New("NIN must be exactly 11 digits")
)

// VerifiedIdentity is the NIMC identity returned by the verification provider.
// Per product decision the provider returns only name, DOB and gender; state of
// residence and LGA are customer-entered profile fields.
type VerifiedIdentity struct {
	NIN             string `json:"nin"`
	FirstName       string `json:"first_name"`
	MiddleName      string `json:"middle_name,omitempty"`
	LastName        string `json:"last_name"`
	FullName        string `json:"full_name"`
	DOB             string `json:"dob"`
	Gender          string `json:"gender"`
	VerificationRef string `json:"nin_verification_ref,omitempty"`
}

// LivenessSession is a hosted liveness check that the customer completes in the
// browser. Status is pending | passed | failed | expired.
type LivenessSession struct {
	ID                 string `json:"id"`
	Status             string `json:"status"`
	URL                string `json:"url,omitempty"`
	Live               bool   `json:"live,omitempty"`
	Score              int    `json:"score,omitempty"`
	UsableForFaceMatch bool   `json:"usable_for_face_match,omitempty"`
}

// FaceMatchRequest compares the customer's NIN photo against a passed liveness session.
type FaceMatchRequest struct {
	CustomerID        string
	NIN               string
	FirstName         string
	LastName          string
	LivenessSessionID string
}

// FaceMatchResult is the outcome of the biometric comparison.
type FaceMatchResult struct {
	Matched        bool
	Score          int
	LivenessPassed bool
	Status         string // matched | not_matched | unavailable
	ProviderRef    string
	Reason         string
}

// VerificationProvider isolates the identity/liveness vendor (Bytid) behind a port.
type VerificationProvider interface {
	Name() string
	// LookupNIN fetches the registry identity (name, DOB, gender) for an 11-digit NIN.
	LookupNIN(ctx context.Context, nin string) (*VerifiedIdentity, error)
	// StartLiveness opens a hosted liveness session.
	StartLiveness(ctx context.Context, reference, redirectURL string) (LivenessSession, error)
	// GetLiveness polls the outcome of a hosted liveness session.
	GetLiveness(ctx context.Context, sessionID string) (LivenessSession, error)
	// FaceMatch compares the NIN photo against a passed liveness session.
	FaceMatch(ctx context.Context, req FaceMatchRequest) (FaceMatchResult, error)
	// VerifyWebhookSignature validates a Bytid webhook signature.
	VerifyWebhookSignature(signatureHeader string, rawBody []byte) bool
}
