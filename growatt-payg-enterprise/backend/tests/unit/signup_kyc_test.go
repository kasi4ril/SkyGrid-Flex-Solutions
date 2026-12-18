package unit_test

import (
	"context"
	"testing"

	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/adapters/bytid"
	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/adapters/notifications"
	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/adapters/payments"
	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/domain"
	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/service"
)

func TestSignupService_NINAndPhoneOTPFlow(t *testing.T) {
	verifier := bytid.NewAdapter(bytid.Config{Env: "development"})
	svc := service.NewSignupService("development", verifier, notifications.NewUnifiedNotifier())
	ctx := context.Background()

	// Invalid NIN format is rejected at send-otp
	if _, err := svc.SendOTP(ctx, "123", "08031234567"); err != service.ErrInvalidNIN {
		t.Fatalf("expected ErrInvalidNIN, got %v", err)
	}

	// OTP-first: sending an OTP does NOT call the NIMC lookup, so a 000-prefixed
	// NIN still dispatches an OTP; the not-found error surfaces after OTP verify.
	res, err := svc.SendOTP(ctx, "11223344556", "08031234567")
	if err != nil {
		t.Fatalf("SendOTP failed: %v", err)
	}
	if res.ChallengeID == "" || res.DevCode == "" {
		t.Fatalf("expected signup_id and dev_code, got %+v", res)
	}

	// Wrong OTP is rejected (no provider lookup)
	if _, err := svc.VerifyOTP(ctx, res.ChallengeID, "999999"); err != service.ErrInvalidSignupOTP {
		t.Fatalf("expected ErrInvalidSignupOTP, got %v", err)
	}

	// Correct OTP triggers the lookup and issues a verification token (name/DOB/gender only)
	verified, err := svc.VerifyOTP(ctx, res.ChallengeID, res.DevCode)
	if err != nil {
		t.Fatalf("VerifyOTP failed: %v", err)
	}
	if verified.Token == "" {
		t.Fatal("expected non-empty verification token")
	}
	if verified.Identity.FullName != "Babatunde Ifeanyi Adeyemi" {
		t.Errorf("unexpected identity: %s", verified.Identity.FullName)
	}
	if verified.Identity.DOB != "1988-06-14" || verified.Identity.Gender != "Male" {
		t.Errorf("expected DOB/gender from provider, got %s/%s", verified.Identity.DOB, verified.Identity.Gender)
	}

	// Token is single-use
	if _, err := svc.ConsumeToken(verified.Token); err != nil {
		t.Fatalf("first ConsumeToken failed: %v", err)
	}
	if _, err := svc.ConsumeToken(verified.Token); err != service.ErrInvalidSignupToken {
		t.Fatalf("expected second ConsumeToken to fail, got %v", err)
	}

	// OTP verified for a NIN that is not in the registry → not-found error
	nf, _ := svc.SendOTP(ctx, "00000000000", "08031234567")
	if _, err := svc.VerifyOTP(ctx, nf.ChallengeID, nf.DevCode); err != service.ErrNINNotFound {
		t.Fatalf("expected ErrNINNotFound after OTP verify, got %v", err)
	}
}

func TestCustomerService_WalletRequiresKYCAndLiveness(t *testing.T) {
	engine := payments.NewMultiRailPaymentEngine(payments.GatewaySecrets{
		PaystackSecretKey:   "sk_test_key",
		MoniepointSecretKey: "mk_test_key",
		OPaySecretKey:       "op_test_key",
	})
	verifier := bytid.NewAdapter(bytid.Config{Env: "development"})
	svc := service.NewCustomerService(engine, verifier)
	ctx := context.Background()

	// New signup: customer created with NO wallet and KYC NOT_STARTED
	profile, err := svc.CreateCustomer(ctx, &domain.CustomerProfile{
		CustomerID: "CUST-NG-TEST0001",
		UserID:     "CUST-NG-TEST0001",
		FullName:   "Test Customer",
		Phone:      "08031234567",
		Email:      "test.customer@example.com",
		NINHash:    "hash",
		NINLast4:   "4556",
		PendingNIN: "11223344556",
		ContractID: "CTR-NG-2026-0001",
	})
	if err != nil {
		t.Fatalf("CreateCustomer failed: %v", err)
	}
	if profile.Wallet != nil {
		t.Fatalf("expected no wallet at signup, got %+v", profile.Wallet)
	}
	if profile.KYCStatus != domain.KYCStatusNotStarted {
		t.Fatalf("expected NOT_STARTED KYC, got %s", profile.KYCStatus)
	}

	// Dashboard is LOCKED before KYC
	if profile.DashboardState != domain.DashboardLocked {
		t.Fatalf("expected LOCKED dashboard before KYC, got %s", profile.DashboardState)
	}

	// Contact-first: KYC cannot complete (or start liveness) before contact confirmation
	if _, err := svc.CompleteKYC(ctx, service.LivenessValidationRequest{
		CustomerID: profile.CustomerID, BVN: "22345678901",
	}); err != service.ErrContactRequired {
		t.Fatalf("expected ErrContactRequired, got %v", err)
	}
	if _, err := svc.StartLiveness(ctx, profile.CustomerID, ""); err != service.ErrContactRequired {
		t.Fatalf("expected ErrContactRequired on StartLiveness, got %v", err)
	}

	// Step 1: confirm contact details
	if _, err := svc.ConfirmContactDetails(ctx, service.ContactDetailsRequest{
		CustomerID: profile.CustomerID, ActivePhone: "08031234567", Email: "test.customer@example.com",
		StateOfResidence: "Lagos", LGA: "Ikeja", StreetAddress: "12 Allen Ave",
	}); err != nil {
		t.Fatalf("ConfirmContactDetails failed: %v", err)
	}

	// Step 2: start liveness session
	live, err := svc.StartLiveness(ctx, profile.CustomerID, "")
	if err != nil || live.SessionID == "" {
		t.Fatalf("StartLiveness failed: %v %+v", err, live)
	}

	// Step 3: complete liveness + face-match against a NIN the dev provider knows
	// (seed the pending NIN the way registration does).

	result, err := svc.CompleteKYC(ctx, service.LivenessValidationRequest{
		CustomerID:        profile.CustomerID,
		LivenessSessionID: live.SessionID,
		BVN:               "22345678901",
	})
	if err != nil {
		t.Fatalf("CompleteKYC failed: %v", err)
	}
	if result.KYCStatus != domain.KYCStatusVerified {
		t.Errorf("expected VERIFIED, got %s", result.KYCStatus)
	}
	if result.Wallet == nil || result.Wallet.AccountNumber == "" {
		t.Fatalf("expected provisioned wallet with account number, got %+v", result.Wallet)
	}
	if result.FaceMatchScore < bytid.FaceMatchThreshold {
		t.Errorf("expected face-match score >= %d, got %d", bytid.FaceMatchThreshold, result.FaceMatchScore)
	}

	// Dashboard unlocked to PREVIEW (KYC verified, not commissioned)
	after, _ := svc.GetCustomer(profile.CustomerID)
	if after.DashboardState != domain.DashboardPreview {
		t.Errorf("expected PREVIEW dashboard after KYC, got %s", after.DashboardState)
	}

	// MarkCommissioned flips dashboard to LIVE
	svc.MarkCommissioned(profile.CustomerID, "DEV-TEST-001")
	live2, _ := svc.GetCustomer(profile.CustomerID)
	if live2.DashboardState != domain.DashboardLive {
		t.Errorf("expected LIVE dashboard after commissioning, got %s", live2.DashboardState)
	}

	// KYC cannot be completed twice
	if _, err := svc.CompleteKYC(ctx, service.LivenessValidationRequest{
		CustomerID: profile.CustomerID, LivenessSessionID: live.SessionID,
	}); err != service.ErrKYCAlreadyCompleted {
		t.Fatalf("expected ErrKYCAlreadyCompleted, got %v", err)
	}
}


