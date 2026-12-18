package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/domain"
)

var (
	ErrInstallationRecordNotFound = errors.New("installation record not found")
	ErrInstallationAlreadyDone    = errors.New("this installation is already completed and locked")
	ErrCounselNotScheduled        = errors.New("installation is not scheduled yet")
	ErrMissingSignature           = errors.New("engineer name and e-signature are required")
	ErrMissingRequiredPhoto       = errors.New("both mandatory photos are required: battery+inverter setup and house exterior")
	ErrMissingRequiredTest        = errors.New("a mandatory commissioning test is missing")
	ErrPriceNotApproved           = errors.New("the manager-approved final price is required before scheduling")
	ErrInvalidAsset               = errors.New("at least an inverter, a panel array and a battery must be recorded")
)

// Test codes and pass rules — server-side authoritative thresholds.
const (
	TestEarthingResistance  = "EARTHING_RESISTANCE"
	TestInverterFaultCode   = "INVERTER_FAULT_CODE"
	TestPVVoc               = "PV_STRING_VOC"
	TestPVIsc               = "PV_STRING_ISC"
	TestBatteryVoltage      = "BATTERY_VOLTAGE"
	TestBatterySoC          = "BATTERY_SOC"
	TestACVoltage           = "AC_OUTPUT_VOLTAGE"
	TestACFrequency         = "AC_OUTPUT_FREQUENCY"
	TestInsulationResistance = "INSULATION_RESISTANCE"
	TestTamperSeal          = "TAMPER_SEAL_SEALED"
	TestHeartbeatHandshake  = "HEARTBEAT_HANDSHAKE"
)

// installerTests is the canonical set of mandatory commission tests.
var mandatoryTests = []string{
	TestEarthingResistance, TestInverterFaultCode, TestPVVoc, TestPVIsc,
	TestBatteryVoltage, TestBatterySoC, TestACVoltage, TestACFrequency,
	TestInsulationResistance, TestTamperSeal, TestHeartbeatHandshake,
}

// InstallationRecordService owns the field installation form lifecycle.
type InstallationRecordService struct {
	mu        sync.RWMutex
	records   map[string]*domain.InstallationRecord
	byCustomer map[string]string // customer_reference -> record id
	byWorkOrder map[string]string
	customers *CustomerService
	now       func() time.Time
	committer func(rec *domain.InstallationRecord, customerID string) (string, error)
}

// NewInstallationRecordService constructs the installation record service.
// optional customers dependency is used to look up the customer and to flip
// their dashboard from PREVIEW to LIVE on completion.
func NewInstallationRecordService(optional ...any) *InstallationRecordService {
	svc := &InstallationRecordService{
		records:    make(map[string]*domain.InstallationRecord),
		byCustomer: make(map[string]string),
		byWorkOrder: make(map[string]string),
		now:        func() time.Time { return time.Now().UTC() },
	}
	for _, o := range optional {
		if c, ok := o.(*CustomerService); ok {
			svc.customers = c
		}
	}
	return svc
}

// SetDeviceCommitter installs a callback invoked at completion to push the
// commissioned device through the telemetry/VFS layer. It returns the device id.
func (s *InstallationRecordService) SetDeviceCommitter(fn func(rec *domain.InstallationRecord, customerID string) (string, error)) {
	s.committer = fn
}

func cloneRecord(r *domain.InstallationRecord) *domain.InstallationRecord {
	cp := *r
	if r.InstalledAt != nil { t := *r.InstalledAt; cp.InstalledAt = &t }
	if r.ScheduledDate != nil { t := *r.ScheduledDate; cp.ScheduledDate = &t }
	if r.ApprovedAt != nil { t := *r.ApprovedAt; cp.ApprovedAt = &t }
	if r.SignedAt != nil { t := *r.SignedAt; cp.SignedAt = &t }
	if r.SubmittedAt != nil { t := *r.SubmittedAt; cp.SubmittedAt = &t }
	if r.CompletedAt != nil { t := *r.CompletedAt; cp.CompletedAt = &t }
	cp.Assets = append([]domain.InstalledAsset(nil), r.Assets...)
	cp.Tests = append([]domain.InstallationTest(nil), r.Tests...)
	cp.Photos = append([]domain.InstallationPhoto(nil), r.Photos...)
	cp.FailureReasons = append([]string(nil), r.FailureReasons...)
	return &cp
}

// ScheduleInstallation creates (or replaces) the work order for a customer,
// set to SCHEDULED, with the assigned engineer and date. Requires KYC-verified
// customer with a reference.
func (s *InstallationRecordService) ScheduleInstallation(ctx context.Context, customerReference, engineerID, engineerName string, scheduledDate *time.Time, assignedBy string) (*domain.InstallationRecord, error) {
	ref := strings.ToUpper(strings.TrimSpace(customerReference))
	if s.customers == nil {
		return nil, errors.New("customer service unavailable")
	}
	profile, err := s.customers.GetCustomerByReference(ref)
	if err != nil {
		return nil, ErrCustomerNotFound
	}
	if profile.KYCStatus != domain.KYCStatusVerified {
		return nil, errors.New("customer KYC must be verified before installation can be scheduled")
	}

	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()

	if id, ok := s.byCustomer[ref]; ok {
		rec := s.records[id]
		if rec.IsTerminal() {
			return nil, ErrInstallationAlreadyDone
		}
		rec.JobState = domain.InstallStateScheduled
		rec.EngineerID = engineerID
		rec.EngineerName = engineerName
		rec.ScheduledDate = scheduledDate
		rec.AssignedBy = assignedBy
		rec.UpdatedAt = now
		return cloneRecord(rec), nil
	}

	id := fmt.Sprintf("INST-%s", strings.ToUpper(newRandomTokenHex(4)))
	rec := &domain.InstallationRecord{
		ID:                id,
		WorkOrderNumber:   fmt.Sprintf("WO-INST-2026-%s", strings.ToUpper(newRandomTokenHex(3))),
		JobState:          domain.InstallStateScheduled,
		CustomerID:        profile.CustomerID,
		CustomerReference: profile.CustomerReference,
		CustomerName:      profile.FullName,
		CustomerPhone:     profile.Phone,
		CustomerEmail:     profile.Email,
		SiteAddress:       profile.StreetAddress,
		GPSLat:            profile.GPSLat,
		GPSLng:            profile.GPSLng,
		EngineerID:        engineerID,
		EngineerName:      engineerName,
		ScheduledDate:     scheduledDate,
		AssignedBy:        assignedBy,
		Notes:             profile.PackageName,
		CreatedAt:         now,
		UpdatedAt:         now,
	}
	s.records[id] = rec
	s.byCustomer[ref] = id
	s.byWorkOrder[rec.WorkOrderNumber] = id
	return cloneRecord(rec), nil
}

// ApproveFinalPrice records the manager-approved final price. The engineer is
// informed of this price (returned in the engineer's form prefill).
func (s *InstallationRecordService) ApproveFinalPrice(recordID, approvedBy string, priceKobo int64, notes string) (*domain.InstallationRecord, error) {
	if priceKobo <= 0 {
		return nil, errors.New("approved price must be greater than zero")
	}
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.records[recordID]
	if !ok {
		return nil, ErrInstallationRecordNotFound
	}
	if rec.IsTerminal() {
		return nil, ErrInstallationAlreadyDone
	}
	rec.ApprovedPriceKobo = priceKobo
	rec.ApprovedBy = approvedBy
	rec.ApprovedAt = &now
	if strings.TrimSpace(notes) != "" {
		rec.Notes = strings.TrimSpace(notes)
	}
	rec.UpdatedAt = now
	return cloneRecord(rec), nil
}

// GetByID / GetByReference / GetByWorkOrder
func (s *InstallationRecordService) GetByID(id string) (*domain.InstallationRecord, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	rec, ok := s.records[strings.TrimSpace(id)]
	if !ok {
		return nil, ErrInstallationRecordNotFound
	}
	return cloneRecord(rec), nil
}

func (s *InstallationRecordService) GetByReference(ref string) (*domain.InstallationRecord, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	id, ok := s.byCustomer[strings.ToUpper(strings.TrimSpace(ref))]
	if !ok {
		return nil, ErrInstallationRecordNotFound
	}
	return cloneRecord(s.records[id]), nil
}

// SubmitFormInput is the field engineer's installation form submission.
type SubmitFormInput struct {
	RecordID          string                      `json:"record_id,omitempty"`
	CustomerReference string                      `json:"customer_reference,omitempty"`
	EngineerID        string                      `json:"engineer_id,omitempty"`
	EngineerName      string                      `json:"engineer_name"`
	EngineerSignature string                      `json:"engineer_signature"`
	EngineerComment   string                      `json:"engineer_comment,omitempty"`
	InstalledAt       *time.Time                  `json:"installed_at,omitempty"`
	GPSLat            float64                     `json:"gps_lat,omitempty"`
	GPSLng            float64                     `json:"gps_lng,omitempty"`
	SiteAddress       string                      `json:"site_address,omitempty"`
	Assets            []domain.InstalledAsset     `json:"installed_assets"`
	Tests             []domain.InstallationTest   `json:"tests"`
	Photos            []domain.InstallationPhoto  `json:"photos"`
	IdempotencyKey    string                      `json:"idempotency_key,omitempty"`
}

// SubmitInstallationForm validates the engineer's submission server-side and:
//   - all mandatory tests pass + assets + 2 photos + signature → COMPLETED,
//     customer dashboard PREVIEW → LIVE, VFS device committed
//   - otherwise → REWORK_REQUIRED with failure reasons (nothing goes live)
func (s *InstallationRecordService) SubmitInstallationForm(ctx context.Context, in SubmitFormInput) (*domain.SubmissionResult, error) {
	s.mu.Lock()
	var rec *domain.InstallationRecord
	if in.RecordID != "" {
		rec = s.records[in.RecordID]
	} else if in.CustomerReference != "" {
		if id, ok := s.byCustomer[strings.ToUpper(strings.TrimSpace(in.CustomerReference))]; ok {
			rec = s.records[id]
		}
	}
	if rec == nil {
		s.mu.Unlock()
		return nil, ErrInstallationRecordNotFound
	}
	if rec.IsTerminal() {
		s.mu.Unlock()
		return nil, ErrInstallationAlreadyDone
	}
	// Idempotent replay: same key returns the stored result without re-applying.
	if in.IdempotencyKey != "" && rec.IdempotencyKey == in.IdempotencyKey && rec.JobState == domain.InstallStateCompleted {
		out := cloneRecord(rec)
		s.mu.Unlock()
		return &domain.SubmissionResult{Record: out, Passed: true, DashboardState: domain.DashboardLive}, nil
	}
	if rec.JobState != domain.InstallStateScheduled && rec.JobState != domain.InstallStateSubmitted && rec.JobState != domain.InstallStateReworkNeeded {
		// Allow direct submission from a scheduled job; block if state is DRAFT.
	}
	s.mu.Unlock()

	// --- Compute server-authoritative pass/fail on every test ---
	tests := append([]domain.InstallationTest(nil), in.Tests...)
	for i := range tests {
		tests[i].Passed = evaluateTest(tests[i])
	}
	in.Tests = tests

	// --- Validate inputs ---
	failures := validateSubmission(in)

	now := s.now()
	rec.Assets = append([]domain.InstalledAsset(nil), in.Assets...)
	rec.Tests = append([]domain.InstallationTest(nil), tests...)
	rec.Photos = append([]domain.InstallationPhoto(nil), in.Photos...)
	if in.InstalledAt != nil {
		rec.InstalledAt = in.InstalledAt
	} else {
		rec.InstalledAt = &now
	}
	if in.GPSLat != 0 || in.GPSLng != 0 {
		rec.GPSLat = in.GPSLat
		rec.GPSLng = in.GPSLng
	}
	if strings.TrimSpace(in.SiteAddress) != "" {
		rec.SiteAddress = strings.TrimSpace(in.SiteAddress)
	}
	if strings.TrimSpace(in.EngineerID) != "" {
		rec.EngineerID = strings.TrimSpace(in.EngineerID)
	}
	rec.EngineerName = strings.TrimSpace(in.EngineerName)
	rec.EngineerSignature = strings.TrimSpace(in.EngineerSignature)
	rec.EngineerComment = strings.TrimSpace(in.EngineerComment)
	rec.SignedAt = &now
	rec.SubmittedAt = &now
	rec.IdempotencyKey = in.IdempotencyKey
	rec.UpdatedAt = now
	rec.FailureReasons = failures

	if len(failures) > 0 {
		rec.JobState = domain.InstallStateReworkNeeded
		s.mu.Lock()
		s.records[rec.ID] = rec
		s.mu.Unlock()
		return &domain.SubmissionResult{Record: cloneRecord(rec), Passed: false, FailureReasons: failures}, nil
	}

	// --- Success: complete, commit the device, flip dashboard LIVE ---
	completedAt := now
	rec.JobState = domain.InstallStateCompleted
	rec.CompletedAt = &completedAt

	var deviceID string
	if s.committer != nil {
		id, err := s.committer(rec, rec.CustomerID)
		if err != nil {
			rec.JobState = domain.InstallStateReworkNeeded
			rec.FailureReasons = []string{"device commissioning failed: " + err.Error()}
			s.mu.Lock()
			s.records[rec.ID] = rec
			s.mu.Unlock()
			return &domain.SubmissionResult{Record: cloneRecord(rec), Passed: false, FailureReasons: rec.FailureReasons}, nil
		}
		deviceID = id
	}
	if s.customers != nil {
		s.customers.MarkCommissioned(rec.CustomerID, deviceID)
	}
	s.mu.Lock()
	s.records[rec.ID] = rec
	s.mu.Unlock()

	return &domain.SubmissionResult{
		Record:         cloneRecord(rec),
		Passed:         true,
		DashboardState: domain.DashboardLive,
	}, nil
}

// validateSubmission enforces mandatory assets, tests, photos and sign-off.
// Client-supplied Passed flags are ignored; the server computes them.
func validateSubmission(in SubmitFormInput) []string {
	var failures []string

	if strings.TrimSpace(in.EngineerName) == "" || strings.TrimSpace(in.EngineerSignature) == "" {
		failures = append(failures, ErrMissingSignature.Error())
	}

	// Required assets: inverter, at least one panel, at least one battery.
	kinds := map[domain.InstalledAssetKind]bool{}
	for _, a := range in.Assets {
		kinds[a.Kind] = true
	}
	if !kinds[domain.AssetKindInverter] || !kinds[domain.AssetKindPanel] || !kinds[domain.AssetKindBattery] {
		failures = append(failures, ErrInvalidAsset.Error())
	}

	// Mandatory photos.
	havePhoto := map[string]bool{}
	for _, p := range in.Photos {
		havePhoto[p.PhotoType] = true
	}
	if !havePhoto[domain.PhotoBatteryInverterSetup] || !havePhoto[domain.PhotoHouseExterior] {
		failures = append(failures, ErrMissingRequiredPhoto.Error())
	}

	// Mandatory tests with server-side thresholds.
	testMap := map[string]domain.InstallationTest{}
	for _, t := range in.Tests {
		testMap[t.Code] = t
	}
	mandatory := map[string]bool{}
	for _, code := range mandatoryTests {
		mandatory[code] = true
		t, ok := testMap[code]
		if !ok {
			failures = append(failures, fmt.Sprintf("%s: %s", ErrMissingRequiredTest.Error(), code))
			continue
		}
		if !evaluateTest(t) {
			failures = append(failures, fmt.Sprintf("%s failed (%s)", code, t.Threshold))
		}
	}
	return failures
}

// evaluateTest applies the authoritative threshold for each test code.
func evaluateTest(t domain.InstallationTest) bool {
	switch t.Code {
	case TestEarthingResistance:
		return t.MeasuredValue > 0 && t.MeasuredValue <= 5.0
	case TestInverterFaultCode:
		return t.MeasuredValue == 0
	case TestPVVoc:
		return t.MeasuredValue > 0 && t.MeasuredValue <= 600
	case TestPVIsc:
		return t.MeasuredValue > 0 && t.MeasuredValue <= 30
	case TestBatteryVoltage:
		return t.MeasuredValue >= 40 && t.MeasuredValue <= 60
	case TestBatterySoC:
		return t.MeasuredValue >= 20 && t.MeasuredValue <= 100
	case TestACVoltage:
		return t.MeasuredValue >= 215 && t.MeasuredValue <= 245
	case TestACFrequency:
		return t.MeasuredValue >= 49 && t.MeasuredValue <= 51
	case TestInsulationResistance:
		return t.MeasuredValue >= 1
	case TestTamperSeal:
		return t.MeasuredBool
	case TestHeartbeatHandshake:
		return t.MeasuredBool
	default:
		return t.Passed
	}
}

// ListByEngineer returns all installation records assigned to an engineer.
func (s *InstallationRecordService) ListByEngineer(engineerID string) []*domain.InstallationRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []*domain.InstallationRecord
	for _, r := range s.records {
		if r.EngineerID == engineerID || engineerID == "" {
			out = append(out, cloneRecord(r))
		}
	}
	return out
}

// CustomerAssets returns the hardware passport for a customer reference.
func (s *InstallationRecordService) CustomerAssets(customerReference string) (*domain.InstallationRecord, error) {
	return s.GetByReference(customerReference)
}
