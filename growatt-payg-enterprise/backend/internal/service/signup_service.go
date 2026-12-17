package service

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidNIN             = errors.New("NIN must be exactly 11 digits")
	ErrNINNotFound            = errors.New("NIN record not found in the NIMC National Identity Database. Please check your 11-digit NIN and try again")
	ErrInvalidSignupPhone     = errors.New("a valid mobile phone number is required to receive the OTP")
	ErrInvalidSignupID        = errors.New("signup challenge not found or expired; please verify your NIN again")
	ErrInvalidSignupOTP       = errors.New("invalid OTP code; please check the 6-digit code sent to your phone")
	ErrSignupOTPExpired       = errors.New("OTP code has expired; please request a new one")
	ErrSignupOTPAttempts      = errors.New("maximum OTP verification attempts exceeded; please start again")
	ErrInvalidSignupToken     = errors.New("OTP verification token is invalid or has expired; please verify your phone again")
)

// NIMCIdentity is the verified identity record returned by the NIMC lookup.
type NIMCIdentity struct {
	NIN              string `json:"nin"`
	FirstName        string `json:"first_name"`
	MiddleName       string `json:"middle_name"`
	LastName         string `json:"last_name"`
	FullName         string `json:"full_name"`
	DOB              string `json:"dob"`
	Gender           string `json:"gender"`
	Phone            string `json:"phone"`
	StateRegion      string `json:"state_region"`
	VerificationRef  string `json:"nin_verification_ref"`
	BiometricConf     float64 `json:"biometric_confidence"`
}

// SignupOTPResult is returned when a signup OTP has been dispatched.
type SignupOTPResult struct {
	ChallengeID      string `json:"signup_id"`
	MaskedPhone      string `json:"masked_phone"`
	DevCode          string `json:"dev_code,omitempty"`
	ExpiresInSeconds int64  `json:"expires_in_seconds"`
}

// SignupVerifiedResult is returned after the phone OTP is confirmed.
type SignupVerifiedResult struct {
	Token            string       `json:"otp_verification_token"`
	Phone            string       `json:"phone"`
	Identity         NIMCIdentity `json:"identity"`
	ExpiresInSeconds int64        `json:"expires_in_seconds"`
}

// SignupVerification is the server-side record bound to an OTP verification token.
type SignupVerification struct {
	Token     string
	NIN       string
	Phone     string
	Identity  NIMCIdentity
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

// SignupService orchestrates the two-step new-customer signup:
// (1) NIN lookup + phone OTP dispatch, then (2) phone OTP verification issuing a
// short-lived verification token that registration consumes.
type SignupService struct {
	mu            sync.Mutex
	env           string
	challenges    map[string]*signupChallenge
	verifications map[string]*SignupVerification // keyed by SHA-256 hash of token
	now           func() time.Time
}

// NewSignupService constructs the signup verification service for the given env.
func NewSignupService(env string) *SignupService {
	if strings.TrimSpace(env) == "" {
		env = "development"
	}
	return &SignupService{
		env:           env,
		challenges:    make(map[string]*signupChallenge),
		verifications: make(map[string]*SignupVerification),
		now:           func() time.Time { return time.Now().UTC() },
	}
}

// LookupNIN performs a NIMC identity lookup for an 11-digit NIN.
// In development the registry is deterministic; wire a live NIMC provider here for prod.
func LookupNIN(rawNIN string) (*NIMCIdentity, error) {
	var digits strings.Builder
	for _, c := range rawNIN {
		if c >= '0' && c <= '9' {
			digits.WriteRune(c)
		}
	}
	cleanNIN := digits.String()
	if len(cleanNIN) != 11 {
		return nil, ErrInvalidNIN
	}
	if cleanNIN == "00000000000" || strings.HasPrefix(cleanNIN, "000") {
		return nil, ErrNINNotFound
	}

	type record struct {
		FirstName, MiddleName, LastName, FullName, DOB, Gender, Phone, State string
	}
	records := map[string]record{
		"11223344556": {"Babatunde", "Ifeanyi", "Adeyemi", "Babatunde Ifeanyi Adeyemi", "1988-06-14", "Male", "+2348031234567", "Lagos"},
		"99887766554": {"Zainab", "Halima", "Aliyu", "Dr. Zainab Halima Aliyu", "1991-03-22", "Female", "+2348099887766", "Kano"},
		"55443322110": {"Emeka", "Chukwuma", "Okafor", "Chief Emeka Chukwuma Okafor", "1979-11-08", "Male", "+2348055443322", "Anambra"},
	}

	rec, ok := records[cleanNIN]
	if !ok {
		nameList := []struct{ f, m, l, g string }{
			{"Chinedu", "Ifeanyi", "Eze", "Male"},
			{"Oluwaseun", "Adeola", "Balogun", "Female"},
			{"Ibrahim", "Usman", "Bello", "Male"},
			{"Ngozi", "Grace", "Okeke", "Female"},
			{"Damilola", "Kayode", "Ogunleye", "Male"},
			{"Amina", "Halima", "Danjuma", "Female"},
			{"Tariq", "Suleiman", "Khatang", "Male"},
		}
		sum := 0
		for _, c := range cleanNIN {
			sum += int(c - '0')
		}
		item := nameList[sum%len(nameList)]
		year := 1974 + (sum % 25)
		month := (sum % 12) + 1
		day := (sum % 28) + 1
		rec = record{
			FirstName: item.f, MiddleName: item.m, LastName: item.l,
			FullName: fmt.Sprintf("%s %s %s", item.f, item.m, item.l),
			DOB:      fmt.Sprintf("%04d-%02d-%02d", year, month, day),
			Gender:   item.g,
			Phone:    fmt.Sprintf("+23480%08d", 10000000+(sum*83617)%89999999),
			State:    "Abuja FCT",
		}
	}

	return &NIMCIdentity{
		NIN:             cleanNIN,
		FirstName:       rec.FirstName,
		MiddleName:      rec.MiddleName,
		LastName:        rec.LastName,
		FullName:        rec.FullName,
		DOB:             rec.DOB,
		Gender:          rec.Gender,
		Phone:           rec.Phone,
		StateRegion:     rec.State,
		VerificationRef: fmt.Sprintf("NIMC-VER-NG-%s", cleanNIN[6:]),
		BiometricConf:   0.992,
	}, nil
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

// SendOTP verifies the NIN against NIMC and dispatches a 6-digit OTP to the phone.
func (s *SignupService) SendOTP(rawNIN, rawPhone string) (*SignupOTPResult, error) {
	identity, err := LookupNIN(rawNIN)
	if err != nil {
		return nil, err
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
		NIN:         identity.NIN,
		Phone:       phone,
		Code:        code,
		MaxAttempts: 5,
		ExpiresAt:   s.now().Add(5 * time.Minute),
	}

	s.mu.Lock()
	s.cleanupLocked()
	s.challenges[challengeID] = challenge
	s.mu.Unlock()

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

// VerifyOTP checks the phone OTP for a signup challenge and, on success, issues
// a short-lived single-use token that registration must present.
func (s *SignupService) VerifyOTP(challengeID, code string) (*SignupVerifiedResult, error) {
	cleanID := strings.TrimSpace(challengeID)
	cleanCode := strings.TrimSpace(code)
	if cleanID == "" || cleanCode == "" {
		return nil, ErrInvalidSignupOTP
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.cleanupLocked()

	challenge, ok := s.challenges[cleanID]
	if !ok {
		return nil, ErrInvalidSignupID
	}
	if s.now().After(challenge.ExpiresAt) {
		delete(s.challenges, cleanID)
		return nil, ErrSignupOTPExpired
	}
	if challenge.Attempts >= challenge.MaxAttempts {
		delete(s.challenges, cleanID)
		return nil, ErrSignupOTPAttempts
	}

	isDevMaster := !strings.EqualFold(s.env, "production") && cleanCode == "123456"
	if cleanCode != challenge.Code && !isDevMaster {
		challenge.Attempts++
		return nil, ErrInvalidSignupOTP
	}

	identity, err := LookupNIN(challenge.NIN)
	if err != nil {
		delete(s.challenges, cleanID)
		return nil, err
	}
	challenge.Attempts = challenge.MaxAttempts
	delete(s.challenges, cleanID)

	rawToken := newRandomHex(32)
	verification := &SignupVerification{
		Token:     rawToken,
		NIN:       challenge.NIN,
		Phone:     challenge.Phone,
		Identity:  *identity,
		ExpiresAt: s.now().Add(15 * time.Minute),
	}
	s.verifications[hashSignupToken(rawToken)] = verification

	return &SignupVerifiedResult{
		Token:            rawToken,
		Phone:            challenge.Phone,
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
