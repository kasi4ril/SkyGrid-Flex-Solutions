package unit_test

import (
	"context"
	"testing"

	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/adapters/payments"
	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/domain"
	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/service"
)

func TestSignupService_NINAndPhoneOTPFlow(t *testing.T) {
	svc := service.NewSignupService("development")

	// Invalid NIN format
	if _, err := svc.SendOTP("123", "08031234567"); err != service.ErrInvalidNIN {
		t.Fatalf("expected ErrInvalidNIN, got %v", err)
	}

	// NIN not found (000 prefix)
	if _, err := svc.SendOTP("00000000000", "08031234567"); err != service.ErrNINNotFound {
		t.Fatalf("expected ErrNINNotFound, got %v", err)
	}

	// Send OTP for a valid NIN
	res, err := svc.SendOTP("11223344556", "08031234567")
	if err != nil {
		t.Fatalf("SendOTP failed: %v", err)
	}
	if res.ChallengeID == "" || res.DevCode == "" {
		t.Fatalf("expected signup_id and dev_code, got %+v", res)
	}

	// Wrong OTP is rejected
	if _, err := svc.VerifyOTP(res.ChallengeID, "999999"); err != service.ErrInvalidSignupOTP {
		t.Fatalf("expected ErrInvalidSignupOTP, got %v", err)
	}

	// Correct OTP issues a verification token
	verified, err := svc.VerifyOTP(res.ChallengeID, res.DevCode)
	if err != nil {
		t.Fatalf("VerifyOTP failed: %v", err)
	}
	if verified.Token == "" {
		t.Fatal("expected non-empty verification token")
	}
	if verified.Identity.FullName != "Babatunde Ifeanyi Adeyemi" {
		t.Errorf("unexpected NIMC identity: %s", verified.Identity.FullName)
	}

	// Token is single-use
	if _, err := svc.ConsumeToken(verified.Token); err != nil {
		t.Fatalf("first ConsumeToken failed: %v", err)
	}
	if _, err := svc.ConsumeToken(verified.Token); err != service.ErrInvalidSignupToken {
		t.Fatalf("expected second ConsumeToken to fail, got %v", err)
	}
}

func TestCustomerService_WalletRequiresKYCAndLiveness(t *testing.T) {
	engine := payments.NewMultiRailPaymentEngine(payments.GatewaySecrets{
		PaystackSecretKey:   "sk_test_key",
		MoniepointSecretKey: "mk_test_key",
		OPaySecretKey:       "op_test_key",
	})
	svc := service.NewCustomerService(engine)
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

	// KYC without liveness is rejected (fail closed) and no wallet appears
	if _, err := svc.CompleteKYC(ctx, service.LivenessValidationRequest{
		CustomerID:       profile.CustomerID,
		BVN:              "22345678901",
		LivenessVerified: false,
	}); err != service.ErrInvalidLiveness {
		t.Fatalf("expected ErrInvalidLiveness, got %v", err)
	}

	// Low-confidence liveness is rejected
	if _, err := svc.CompleteKYC(ctx, service.LivenessValidationRequest{
		CustomerID:         profile.CustomerID,
		BVN:                "22345678901",
		LivenessVerified:   true,
		LivenessConfidence: 60.0,
	}); err != service.ErrLivenessFailed {
		t.Fatalf("expected ErrLivenessFailed, got %v", err)
	}
	p, _ := svc.GetCustomer(profile.CustomerID)
	if p.Wallet != nil {
		t.Fatalf("expected no wallet after failed KYC, got %+v", p.Wallet)
	}

	// Passing liveness + valid BVN verifies KYC and provisions the wallet
	result, err := svc.CompleteKYC(ctx, service.LivenessValidationRequest{
		CustomerID:         profile.CustomerID,
		BVN:                "22345678901",
		LivenessVerified:   true,
		LivenessConfidence: 98.5,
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

	// KYC cannot be completed twice
	if _, err := svc.CompleteKYC(ctx, service.LivenessValidationRequest{
		CustomerID:         profile.CustomerID,
		LivenessVerified:   true,
		LivenessConfidence: 99.0,
	}); err != service.ErrKYCAlreadyCompleted {
		t.Fatalf("expected ErrKYCAlreadyCompleted, got %v", err)
	}
}
