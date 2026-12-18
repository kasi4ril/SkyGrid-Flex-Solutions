package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/ports"
)

var (
	ErrInvalidNIN         = ports.ErrInvalidNINFormat
	ErrNINNotFound        = ports.ErrIdentityNotFound
	ErrInvalidSignupPhone = errors.New("a valid mobile phone number is required to receive the OTP")
	ErrInvalidSignupID    = errors.New("signup challenge not found or expired; please request a new OTP")
	ErrInvalidSignupOTP   = errors.New("invalid OTP code; please check the 6-digit code sent to your phone")
	ErrSignupOTPExpired   = errors.New("OTP code has expired; please request a new one")
	ErrSignupOTPAttempts  = errors.New("maximum OTP verification attempts exceeded; please start again")
	ErrInvalidSignupToken = errors.New("OTP verification token is invalid or has expired; please verify your phone again")
)

// SignupOTPResult is returned when a signup OTP has been dispatched.
type SignupOTPResult struct {
	ChallengeID      string `json:"signup_id"`
	MaskedPhone      string `json:"masked_phone"`
	DevCode          string `json:"dev_code,omitempty"`
	ExpiresInSeconds int64  `json:"expires_in_seconds"`
}

// SignupVerifiedResult is returned after the phone OTP is confirmed. At this
// point the NIN has been looked up with the verification provider and the
// identity (name, DOB, gender only) is returned for locking on the profile.
type SignupVerifiedResult struct {
	Token            string                 `json:"otp_verification_token"`
	Phone            string                 `json:"phone"`
	Identity         ports.VerifiedIdentity `json:"identity"`
	ExpiresInSeconds int64                  `json:"expires_in_seconds"`
}

// SignupVerification is the server-side record bound to an OTP verification token.
type SignupVerification struct {
	Token     string
	NIN       string
	Phone     string
	Identity  ports.VerifiedIdentity
	ExpiresAt time.Time
}

type signupChallenge struct {
	ID          string
	NIN         string
	Phone       string
	Code        string
	Attempts    int
	MaxAttempts int
	ExpiresAt   time.Time
}

// SignupService orchestrates the two-step new-customer signup (OTP first):
//  1. SendOTP — validates the NIN format and dispatches a 6-digit OTP to the phone.
//  2. VerifyOTP — confirms the OTP, THEN looks the NIN up with the verification
//     provider (Bytid), and issues a short-lived token that registration consumes.
//
// The NIMC lookup is deliberately NOT called until the phone is proven, so
// vendor credits are never spent on unverified numbers.
type SignupService struct {
	mu            sync.Mutex
	env           string
	verifier      ports.VerificationProvider
	notifier      ports.NotificationDispatcher
	challenges    map[string]*signupChallenge
	verifications map[string]*SignupVerification // keyed by SHA-256 hash of token
	now           func() time.Time
}

// NewSignupService constructs the signup verification service.
func NewSignupService(env string, verifier ports.VerificationProvider, notifier ports.NotificationDispatcher) *SignupService {
	if strings.TrimSpace(env) == "" {
		env = "development"
	}
	return &SignupService{
		env:           env,
		verifier:      verifier,
		notifier:      notifier,
		challenges:    make(map[string]*signupChallenge),
		verifications: make(map[string]*SignupVerification),
		now:           func() time.Time { return time.Now().UTC() },
	}
}

// LookupNIN fetches the registry identity for an 11-digit NIN via the provider.
func (s *SignupService) LookupNIN(ctx context.Context, rawNIN string) (*ports.VerifiedIdentity, error) {
	if s.verifier == nil {
		return nil, errors.New("identity verification provider is not configured")
	}
	return s.verifier.LookupNIN(ctx, rawNIN)
}

func normalizePhone(raw string) string {
	var digits strings.Builder
	for _, c := range raw {
		if c >= '0' && c <= '9' {
			digits.WriteRune(c)
		}
	}
	return digits.String()
}

// SendOTP validates the NIN format and phone, then dispatches a 6-digit OTP.
// No provider lookup happens here — that waits until the OTP is verified.
func (s *SignupService) SendOTP(_ context.Context, rawNIN, rawPhone string) (*SignupOTPResult, error) {
	var ninDigits strings.Builder
	for _, c := range rawNIN {
		if c >= '0' && c <= '9' {
			ninDigits.WriteRune(c)
		}
	}
	cleanNIN := ninDigits.String()
	if len(cleanNIN) != 11 {
		return nil, ErrInvalidNIN
	}

	phoneDigits := normalizePhone(rawPhone)
	if len(phoneDigits) < 10 || len(phoneDigits) > 14 {
		return nil, ErrInvalidSignupPhone
	}
	phone := strings.TrimSpace(rawPhone)

	code := generateNumericOTP(6)
	challengeID := "SGN-" + strings.ToUpper(newRandomHex(8))
	challenge := &signupChallenge{
		ID:          challengeID,
		NIN:         cleanNIN,
		Phone:       phone,
		Code:        code,
		MaxAttempts: 5,
		ExpiresAt:   s.now().Add(5 * time.Minute),
	}

	s.mu.Lock()
	s.cleanupLocked()
	s.challenges[challengeID] = challenge
	s.mu.Unlock()

	// Dispatch the OTP over the notification adapter (SMS; logged in dev).
	if s.notifier != nil {
		msg := "Your SkyGrid signup verification code is " + code + ". Valid for 5 minutes. Do not share this code."
		_ = s.notifier.SendSMS(context.Background(), phone, msg)
	}

	result := &SignupOTPResult{
		ChallengeID:      challengeID,
		MaskedPhone:      maskPhoneForSignup(phone),
		ExpiresInSeconds: int64((5 * time.Minute).Seconds()),
	}
	if !strings.EqualFold(s.env, "production") {
		result.DevCode = code
	}
	return result, nil
}

// VerifyOTP checks the phone OTP for a signup challenge. Only on success does it
// call the verification provider for the NIN lookup, then issues a short-lived
// single-use token that registration must present.
func (s *SignupService) VerifyOTP(ctx context.Context, challengeID, code string) (*SignupVerifiedResult, error) {
	cleanID := strings.TrimSpace(challengeID)
	cleanCode := strings.TrimSpace(code)
	if cleanID == "" || cleanCode == "" {
		return nil, ErrInvalidSignupOTP
	}

	s.mu.Lock()
	s.cleanupLocked()
	challenge, ok := s.challenges[cleanID]
	if !ok {
		s.mu.Unlock()
		return nil, ErrInvalidSignupID
	}
	if s.now().After(challenge.ExpiresAt) {
		delete(s.challenges, cleanID)
		s.mu.Unlock()
		return nil, ErrSignupOTPExpired
	}
	if challenge.Attempts >= challenge.MaxAttempts {
		delete(s.challenges, cleanID)
		s.mu.Unlock()
		return nil, ErrSignupOTPAttempts
	}
	isDevMaster := !strings.EqualFold(s.env, "production") && cleanCode == "123456"
	if cleanCode != challenge.Code && !isDevMaster {
		challenge.Attempts++
		s.mu.Unlock()
		return nil, ErrInvalidSignupOTP
	}
	// OTP is correct — consume the challenge before the (slow) provider lookup.
	nin := challenge.NIN
	phone := challenge.Phone
	delete(s.challenges, cleanID)
	s.mu.Unlock()

	// Phone is verified: NOW perform the NIMC lookup.
	identity, err := s.LookupNIN(ctx, nin)
	if err != nil {
		return nil, err
	}

	rawToken := newRandomHex(32)
	verification := &SignupVerification{
		Token:     rawToken,
		NIN:       nin,
		Phone:     phone,
		Identity:  *identity,
		ExpiresAt: s.now().Add(15 * time.Minute),
	}

	s.mu.Lock()
	s.verifications[hashSignupToken(rawToken)] = verification
	s.mu.Unlock()

	return &SignupVerifiedResult{
		Token:            rawToken,
		Phone:            phone,
		Identity:         *identity,
		ExpiresInSeconds: int64((15 * time.Minute).Seconds()),
	}, nil
}

// ConsumeToken validates and invalidates a signup verification token.
func (s *SignupService) ConsumeToken(rawToken string) (*SignupVerification, error) {
	clean := strings.TrimSpace(rawToken)
	if clean == "" {
		return nil, ErrInvalidSignupToken
	}
	key := hashSignupToken(clean)

	s.mu.Lock()
	defer s.mu.Unlock()
	s.cleanupLocked()

	ver, ok := s.verifications[key]
	if !ok {
		return nil, ErrInvalidSignupToken
	}
	if s.now().After(ver.ExpiresAt) {
		delete(s.verifications, key)
		return nil, ErrInvalidSignupToken
	}
	delete(s.verifications, key)
	copyVer := *ver
	return &copyVer, nil
}

func (s *SignupService) cleanupLocked() {
	now := s.now()
	for id, ch := range s.challenges {
		if now.After(ch.ExpiresAt) {
			delete(s.challenges, id)
		}
	}
	for key, v := range s.verifications {
		if now.After(v.ExpiresAt) {
			delete(s.verifications, key)
		}
	}
}

func hashSignupToken(token string) string {
	sum := sha256.Sum256([]byte("SKYGRID_SIGNUP_TOKEN:" + token))
	return hex.EncodeToString(sum[:])
}

func maskPhoneForSignup(phone string) string {
	clean := strings.TrimSpace(phone)
	if len(clean) <= 4 {
		return clean
	}
	return strings.Repeat("*", len(clean)-4) + clean[len(clean)-4:]
}

// HashNINForSignup produces the salted PII hash stored on the customer profile.
func HashNINForSignup(nin string) string {
	return hashPIISalted("SKYGRID_PII_SALT_2026", "NIN", strings.TrimSpace(nin))
}
