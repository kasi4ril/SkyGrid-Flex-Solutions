// Package bytid implements the Bytid identity verification adapter behind
// ports.VerificationProvider: NIN lookup, hosted liveness sessions and biometric
// face-match. When no API key is configured it falls back to a deterministic
// development provider so the whole flow is testable offline.
package bytid

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/ports"
)

const (
	defaultBaseURL = "https://api.bytid.com/v1"
	// FaceMatchThreshold is the score (0-100) at or above which a comparison is a match.
	FaceMatchThreshold = 80
)

type Config struct {
	APIKey        string
	BaseURL       string
	WebhookSecret string
	Env           string
}

// Adapter is the live Bytid provider, or a deterministic dev provider when the
// API key is empty.
type Adapter struct {
	apiKey        string
	baseURL       string
	webhookSecret string
	env           string
	httpClient    *http.Client
}

var _ ports.VerificationProvider = (*Adapter)(nil)

// NewAdapter builds a Bytid adapter. A blank APIKey selects the dev provider.
func NewAdapter(cfg Config) *Adapter {
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		base = defaultBaseURL
	}
	env := strings.TrimSpace(cfg.Env)
	if env == "" {
		env = "development"
	}
	return &Adapter{
		apiKey:        strings.TrimSpace(cfg.APIKey),
		baseURL:       base,
		webhookSecret: strings.TrimSpace(cfg.WebhookSecret),
		env:           env,
		httpClient:    &http.Client{Timeout: 30 * time.Second},
	}
}

func (a *Adapter) Configured() bool { return a.apiKey != "" }

func (a *Adapter) Name() string {
	if a.Configured() {
		return "BYTID"
	}
	return "BYTID_DEV"
}

// ----------------------------------------------------------------------------
// NIN lookup
// ----------------------------------------------------------------------------

type lookupEnvelope struct {
	Success bool `json:"success"`
	Data    struct {
		Reference  string `json:"reference"`
		Status     string `json:"status"` // verified | not_found | failed
		FirstName  string `json:"first_name"`
		MiddleName string `json:"middle_name"`
		LastName   string `json:"last_name"`
		DOB        string `json:"date_of_birth"`
		Gender     string `json:"gender"`
	} `json:"data"`
	Error *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

var ninDigits = regexp.MustCompile(`\D`)

func cleanNIN(raw string) string { return ninDigits.ReplaceAllString(raw, "") }

// LookupNIN returns the registry identity (name, DOB, gender) for an 11-digit NIN.
func (a *Adapter) LookupNIN(ctx context.Context, nin string) (*ports.VerifiedIdentity, error) {
	clean := cleanNIN(nin)
	if len(clean) != 11 {
		return nil, ports.ErrInvalidNINFormat
	}
	if !a.Configured() {
		return devIdentity(clean)
	}

	payload := map[string]any{"id_number": clean}
	var env lookupEnvelope
	if err := a.doJSON(ctx, http.MethodPost, "/identity/nin/lookup", payload, &env); err != nil {
		return nil, err
	}
	if !env.Success || env.Data.Status == "not_found" || env.Data.Status == "failed" {
		return nil, ports.ErrIdentityNotFound
	}
	if strings.TrimSpace(env.Data.FirstName) == "" && strings.TrimSpace(env.Data.LastName) == "" {
		return nil, ports.ErrIdentityNotFound
	}
	return &ports.VerifiedIdentity{
		NIN:             clean,
		FirstName:       strings.TrimSpace(env.Data.FirstName),
		MiddleName:      strings.TrimSpace(env.Data.MiddleName),
		LastName:        strings.TrimSpace(env.Data.LastName),
		FullName:        buildFullName(env.Data.FirstName, env.Data.MiddleName, env.Data.LastName),
		DOB:             strings.TrimSpace(env.Data.DOB),
		Gender:          normalizeGender(env.Data.Gender),
		VerificationRef: env.Data.Reference,
	}, nil
}

// ----------------------------------------------------------------------------
// Hosted liveness
// ----------------------------------------------------------------------------

type livenessEnvelope struct {
	Success bool `json:"success"`
	Data    struct {
		ID                 string   `json:"id"`
		Status             string   `json:"status"` // pending | passed | failed | expired
		Live               bool     `json:"live"`
		Score              *int     `json:"score"`
		Reasons            []string `json:"reasons"`
		UsableForFaceMatch bool     `json:"usable_for_face_match"`
		URL                string   `json:"url"`
	} `json:"data"`
	Error *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// StartLiveness opens a hosted liveness session.
func (a *Adapter) StartLiveness(ctx context.Context, reference, redirectURL string) (ports.LivenessSession, error) {
	if !a.Configured() {
		return devStartLiveness(reference), nil
	}
	payload := map[string]any{"reference": reference}
	if redirectURL != "" {
		payload["redirect_url"] = redirectURL
	}
	var env livenessEnvelope
	if err := a.doJSON(ctx, http.MethodPost, "/liveness/sessions", payload, &env); err != nil {
		return ports.LivenessSession{}, err
	}
	if !env.Success {
		return ports.LivenessSession{}, apiError(env.Error)
	}
	return livenessFromEnvelope(env), nil
}

// GetLiveness polls the outcome of a hosted liveness session.
func (a *Adapter) GetLiveness(ctx context.Context, sessionID string) (ports.LivenessSession, error) {
	if sessionID == "" {
		return ports.LivenessSession{}, errors.New("bytid: liveness session id is required")
	}
	if !a.Configured() {
		return devGetLiveness(sessionID), nil
	}
	var env livenessEnvelope
	if err := a.doJSON(ctx, http.MethodGet, "/liveness/sessions/"+sessionID, nil, &env); err != nil {
		return ports.LivenessSession{}, err
	}
	if !env.Success {
		return ports.LivenessSession{}, apiError(env.Error)
	}
	return livenessFromEnvelope(env), nil
}

func livenessFromEnvelope(env livenessEnvelope) ports.LivenessSession {
	score := 0
	if env.Data.Score != nil {
		score = *env.Data.Score
	}
	return ports.LivenessSession{
		ID:                 env.Data.ID,
		Status:             strings.ToLower(strings.TrimSpace(env.Data.Status)),
		URL:                env.Data.URL,
		Live:               env.Data.Live,
		Score:              score,
		UsableForFaceMatch: env.Data.UsableForFaceMatch,
	}
}

// ----------------------------------------------------------------------------
// Biometric face-match
// ----------------------------------------------------------------------------

type faceMatchEnvelope struct {
	Success bool `json:"success"`
	Data    struct {
		Reference  string `json:"reference"`
		Status     string `json:"status"` // verified | not_found | failed
		Message    string `json:"message"`
		FaceMatch  *struct {
			Status   string `json:"status"` // matched | not_matched | unavailable
			Score    int    `json:"score"`
			Liveness string `json:"liveness"` // not_checked | passed
		} `json:"face_match"`
	} `json:"data"`
	Error *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// FaceMatch compares the NIN photo against a passed liveness session. Approval
// requires BOTH a face match (status matched AND score >= threshold) AND
// vendor-confirmed liveness; anything ambiguous fails closed.
func (a *Adapter) FaceMatch(ctx context.Context, req ports.FaceMatchRequest) (ports.FaceMatchResult, error) {
	clean := cleanNIN(req.NIN)
	if len(clean) != 11 {
		return ports.FaceMatchResult{}, ports.ErrInvalidNINFormat
	}
	if !a.Configured() {
		return devFaceMatch(clean, req.LivenessSessionID), nil
	}

	reference := fmt.Sprintf("%s-fm-%d", req.CustomerID, time.Now().UnixNano())
	payload := map[string]any{
		"id_number": clean,
		"reference": reference,
	}
	if strings.TrimSpace(req.FirstName) != "" {
		payload["first_name"] = strings.TrimSpace(req.FirstName)
	}
	if strings.TrimSpace(req.LastName) != "" {
		payload["last_name"] = strings.TrimSpace(req.LastName)
	}
	if strings.TrimSpace(req.LivenessSessionID) != "" {
		payload["liveness_session_id"] = strings.TrimSpace(req.LivenessSessionID)
	}

	var env faceMatchEnvelope
	if err := a.doJSON(ctx, http.MethodPost, "/identity/nin/face-match", payload, &env); err != nil {
		return ports.FaceMatchResult{}, err
	}

	result := ports.FaceMatchResult{
		ProviderRef: firstNonEmpty(env.Data.Reference, reference),
		Reason:      firstNonEmpty(env.Data.Message, errorMessage(env.Error)),
	}

	if !env.Success || env.Data.Status == "not_found" || env.Data.Status == "failed" {
		result.Status = "unavailable"
		if result.Reason == "" {
			result.Reason = "identity could not be verified"
		}
		return result, nil
	}
	if env.Data.FaceMatch == nil {
		// Identity verified but no facial comparison was returned — hold for review.
		result.Status = "unavailable"
		return result, nil
	}

	result.Status = env.Data.FaceMatch.Status
	result.Score = env.Data.FaceMatch.Score
	result.LivenessPassed = strings.EqualFold(env.Data.FaceMatch.Liveness, "passed")

	switch env.Data.FaceMatch.Status {
	case "matched":
		result.Matched = env.Data.FaceMatch.Score >= FaceMatchThreshold
		if !result.Matched {
			result.Reason = fmt.Sprintf("face match score %d is below the %d threshold", env.Data.FaceMatch.Score, FaceMatchThreshold)
		}
	case "not_matched":
		result.Matched = false
	default:
		result.Matched = false
	}
	return result, nil
}

// VerifyWebhookSignature checks the Bytid `t=<ts>,v1=<hex>` scheme over
// "<t>.<raw body>". Timestamps older than five minutes are rejected.
func (a *Adapter) VerifyWebhookSignature(signatureHeader string, rawBody []byte) bool {
	if a.webhookSecret == "" {
		return false
	}
	var ts, sig string
	for _, part := range strings.Split(signatureHeader, ",") {
		kv := strings.SplitN(strings.TrimSpace(part), "=", 2)
		if len(kv) != 2 {
			continue
		}
		switch kv[0] {
		case "t":
			ts = kv[1]
		case "v1":
			sig = kv[1]
		}
	}
	if ts == "" || sig == "" {
		return false
	}
	unix, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return false
	}
	if time.Since(time.Unix(unix, 0)).Abs() > 5*time.Minute {
		return false
	}
	mac := hmac.New(sha256.New, []byte(a.webhookSecret))
	mac.Write([]byte(ts + "."))
	mac.Write(rawBody)
	expected := hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(sig), []byte(expected))
}

func (a *Adapter) doJSON(ctx context.Context, method, path string, body any, out any) error {
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, a.baseURL+path, &buf)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+a.apiKey)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := a.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("bytid: request failed: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("bytid: invalid response (status %d): %w", resp.StatusCode, err)
	}
	if resp.StatusCode >= 400 {
		return fmt.Errorf("bytid: request failed with status %d", resp.StatusCode)
	}
	return nil
}

func apiError(e *struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}) error {
	if e == nil {
		return errors.New("bytid: request failed")
	}
	return fmt.Errorf("bytid: %s: %s", e.Code, e.Message)
}

func errorMessage(e *struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}) string {
	if e == nil {
		return ""
	}
	return e.Message
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func buildFullName(first, middle, last string) string {
	parts := make([]string, 0, 3)
	for _, p := range []string{first, middle, last} {
		if s := strings.TrimSpace(p); s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, " ")
}

func normalizeGender(g string) string {
	switch strings.ToLower(strings.TrimSpace(g)) {
	case "m", "male":
		return "Male"
	case "f", "female":
		return "Female"
	default:
		return strings.TrimSpace(g)
	}
}
