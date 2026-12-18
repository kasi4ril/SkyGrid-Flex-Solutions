package domain

import "time"

// InstallationState is the compact, auditable installation lifecycle that replaces
// the verbose 16-step pipeline for the field installation path.
//
//	DRAFT ──▶ SCHEDULED ──▶ INSTALLATION_SUBMITTED ──▶ COMPLETED
//	                              │
//	                              └──────────▶ REWORK_REQUIRED ──▶ (resubmit)
type InstallationState string

const (
	InstallStateDraft        InstallationState = "DRAFT"
	InstallStateScheduled    InstallationState = "SCHEDULED"
	InstallStateSubmitted    InstallationState = "INSTALLATION_SUBMITTED"
	InstallStateCompleted    InstallationState = "COMPLETED"
	InstallStateReworkNeeded InstallationState = "REWORK_REQUIRED"
)

// InstalledAssetKind classifies a hardware item the field engineer installed.
type InstalledAssetKind string

const (
	AssetKindInverter   InstalledAssetKind = "INVERTER"
	AssetKindPanel      InstalledAssetKind = "PANEL"
	AssetKindBattery    InstalledAssetKind = "BATTERY"
	AssetKindProtection InstalledAssetKind = "PROTECTION"
)

// InstalledAsset is one hardware line recorded by the field engineer:
// inverter, solar panel, battery or a protection device (isolator, SPD, MCB,
// ATS, fuse, earth rod...).
type InstalledAsset struct {
	Kind          InstalledAssetKind `json:"kind"`
	Type          string             `json:"type,omitempty"`           // e.g. HYBRID, MONO_PERK, LIFEPO4, DC_ISOLATOR
	Model         string             `json:"model"`
	Brand         string             `json:"brand,omitempty"`
	CapacityValue float64            `json:"capacity_value,omitempty"` // kVA, W, kWh, A, kA...
	CapacityUnit  string             `json:"capacity_unit,omitempty"`
	Serial        string             `json:"serial,omitempty"`
	Quantity      int                `json:"quantity,omitempty"`
	Specs         map[string]any     `json:"specs,omitempty"`
}

// InstallationTest is a measured commissioning test. Passed is always computed
// server-side from MeasuredValue/MeasuredBool — client-supplied flags are ignored.
type InstallationTest struct {
	Code          string  `json:"code"`
	Label         string  `json:"label,omitempty"`
	MeasuredValue float64 `json:"measured_value,omitempty"`
	MeasuredBool  bool    `json:"measured_bool,omitempty"`
	Unit          string  `json:"unit,omitempty"`
	Threshold     string  `json:"threshold,omitempty"`
	Passed        bool    `json:"passed"`
	Notes         string  `json:"notes,omitempty"`
}

// Mandatory evidence photos for a valid installation submission.
const (
	PhotoBatteryInverterSetup = "BATTERY_INVERTER_SETUP"
	PhotoHouseExterior        = "HOUSE_EXTERIOR"
)

// InstallationRecord is the field engineer's installation form for one customer:
// site/GPS, installed assets, measured tests, evidence photos and the engineer's
// sign-off (name, e-signature, comment).
type InstallationRecord struct {
	ID                string            `json:"id"`
	WorkOrderNumber   string            `json:"work_order_number"`
	JobState          InstallationState `json:"job_state"`
	CustomerID        string            `json:"customer_id"`
	CustomerReference string            `json:"customer_reference"`
	CustomerName      string            `json:"customer_name"`
	CustomerPhone     string            `json:"customer_phone"`
	CustomerEmail     string            `json:"customer_email"`
	SiteAddress       string            `json:"site_address"`
	GPSLat            float64           `json:"gps_lat"`
	GPSLng            float64           `json:"gps_lng"`

	EngineerID     string     `json:"engineer_id,omitempty"`
	EngineerName   string     `json:"engineer_name,omitempty"`
	ScheduledDate  *time.Time `json:"scheduled_date,omitempty"`
	AssignedBy     string     `json:"assigned_by,omitempty"`

	// Manager-approved final price. The engineer sees this read-only.
	ApprovedPriceKobo int64      `json:"approved_price_kobo,omitempty"`
	ApprovedBy        string     `json:"approved_by,omitempty"`
	ApprovedAt        *time.Time `json:"approved_at,omitempty"`

	// Filled by the field installation form submission.
	InstalledAt       *time.Time          `json:"installed_at,omitempty"`
	Assets            []InstalledAsset    `json:"installed_assets"`
	Tests             []InstallationTest  `json:"tests"`
	Photos            []InstallationPhoto `json:"photos"`
	EngineerSignature string              `json:"engineer_signature,omitempty"`
	EngineerComment   string              `json:"engineer_comment,omitempty"`
	SignedAt          *time.Time          `json:"signed_at,omitempty"`
	IdempotencyKey    string              `json:"idempotency_key,omitempty"`
	SubmittedAt       *time.Time          `json:"submitted_at,omitempty"`
	CompletedAt       *time.Time          `json:"completed_at,omitempty"`
	FailureReasons    []string            `json:"failure_reasons,omitempty"`
	Notes             string              `json:"notes,omitempty"`

	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// IsTerminal reports whether the record can no longer be edited.
func (r *InstallationRecord) IsTerminal() bool {
	return r.JobState == InstallStateCompleted
}

// SubmissionResult is returned from SubmitInstallationForm.
type SubmissionResult struct {
	Record         *InstallationRecord `json:"record"`
	Passed         bool                `json:"passed"`
	FailureReasons []string            `json:"failure_reasons,omitempty"`
	DashboardState DashboardDataState  `json:"dashboard_state,omitempty"`
}
