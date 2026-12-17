package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ErrTurnstileFailed is returned when Cloudflare Turnstile rejects the token.
var ErrTurnstileFailed = errors.New("human verification failed; please try the turnstile check again")

type turnstileResponse struct {
	Success    bool     `json:"success"`
	ErrorCodes []string `json:"error-codes"`
}

// VerifyTurnstileToken validates a Cloudflare Turnstile response token against
// the siteverify endpoint. When secret is empty the check is skipped (local dev).
func VerifyTurnstileToken(ctx context.Context, secret, token, remoteIP string) error {
	cleanSecret := strings.TrimSpace(secret)
	if cleanSecret == "" {
		return nil
	}
	cleanToken := strings.TrimSpace(token)
	if cleanToken == "" {
		return ErrTurnstileFailed
	}

	form := url.Values{}
	form.Set("secret", cleanSecret)
	form.Set("response", cleanToken)
	if ip := strings.TrimSpace(remoteIP); ip != "" {
		form.Set("remoteip", ip)
	}

	reqCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost,
		"https://challenges.cloudflare.com/turnstile/v0/siteverify",
		strings.NewReader(form.Encode()))
	if err != nil {
		return fmt.Errorf("%w: %v", ErrTurnstileFailed, err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrTurnstileFailed, err)
	}
	defer resp.Body.Close()

	var parsed turnstileResponse
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return fmt.Errorf("%w: invalid verification response", ErrTurnstileFailed)
	}
	if !parsed.Success {
		return ErrTurnstileFailed
	}
	return nil
}
