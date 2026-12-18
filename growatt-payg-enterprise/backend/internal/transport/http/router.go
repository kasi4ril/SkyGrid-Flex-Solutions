// Package httptransport wires the HTTP router from the transport-independent
// services and handlers. It is the single place where all API routes live.
package httptransport

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/domain"
	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/transport/http/handlers"
	"github.com/SkyGrid-Flex-Solutions/growatt-payg-enterprise/backend/internal/transport/http/middleware"
)

// RouterDeps collects everything the router needs to mount the API surface.
type RouterDeps struct {
	AuthMiddleware       *middleware.AuthMiddleware
	OnboardingHandler    *handlers.StaffOnboardingHandler
	PublicHandler        *handlers.PublicShowroomHandler
	CustomerKYCProfile   *handlers.CustomerKYCProfileHandler
	FintechHandler       *handlers.FintechPaymentHandler
	AdminFieldHandler    *handlers.AdminAndFieldHandler
	AnalyticsHandler     *handlers.CustomerAnalyticsHandler
	DashboardHandler     *handlers.CustomerDashboardHandler
	AIAdvisorHandler     *handlers.AIAdvisorHandler
	GrowattCloudHandler  *handlers.GrowattCloudHandler
	InstallationHandler  *handlers.InstallationHandler
	InstallationField    *handlers.InstallationFieldHandler
	MaintenanceHandler   *handlers.MaintenanceHandler
	FinanceHandler       *handlers.FinanceHandler
	WebRenderer          *handlers.WebRenderer
	StaticDir            string
	VFSRoot              string
	PythonEngineURL      string
	ServiceName          string
}

// NewRouter mounts every REST, webhook, RBAC and web-UI route onto a ServeMux.
func NewRouter(deps RouterDeps) http.Handler {
	mux := http.NewServeMux()

	serviceName := deps.ServiceName
	if serviceName == "" {
		serviceName = "skygrid-growatt-payg-api"
	}

	// System Health & Polyglot Readiness Probe
	mux.HandleFunc("/healthz", withCORS(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"status":                  "healthy",
			"service":                 serviceName,
			"vfs_root":                deps.VFSRoot,
			"python_intelligence_url": deps.PythonEngineURL,
			"server_time_utc":         time.Now().UTC().Format(time.RFC3339),
		})
	}))

	// --- Public Website Showroom & Sizing Calculator ---
	if deps.PublicHandler != nil {
		mux.HandleFunc("/api/v1/public/catalog", withCORS(deps.PublicHandler.HandleGetCatalog))
		mux.HandleFunc("/api/v1/public/calculate-size", withCORS(deps.PublicHandler.HandleCalculateSize))
		mux.HandleFunc("/api/v1/public/leads", withCORS(deps.PublicHandler.HandleCreateLead))
		mux.HandleFunc("/api/v1/public/contact", withCORS(deps.PublicHandler.HandleContactInquiry))
		mux.HandleFunc("/api/v1/public/verify-nin", withCORS(deps.PublicHandler.HandleVerifyNIN))
		mux.HandleFunc("/api/v1/kyc/verify-nin", withCORS(deps.PublicHandler.HandleVerifyNIN))
		mux.HandleFunc("/api/v1/public/signup/send-otp", withCORS(deps.PublicHandler.HandleSignupSendOTP))
		mux.HandleFunc("/api/v1/public/signup/verify-otp", withCORS(deps.PublicHandler.HandleSignupVerifyOTP))
		mux.HandleFunc("/api/v1/public/register-customer", withCORS(deps.PublicHandler.HandleRegisterCustomer))
		mux.HandleFunc("/api/v1/auth/register-customer", withCORS(deps.PublicHandler.HandleRegisterCustomer))
		mux.HandleFunc("/api/v1/customers/register", withCORS(deps.PublicHandler.HandleRegisterCustomer))
	}

	// --- Customer profile, KYC (liveness) & wallet gating ---
	if deps.CustomerKYCProfile != nil {
		ck := deps.CustomerKYCProfile
		mux.HandleFunc("/api/v1/customers/", withCORS(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case strings.HasSuffix(r.URL.Path, "/profile"):
				if r.Method == http.MethodPut || r.Method == http.MethodPost {
					ck.HandleUpdateProfile(w, r)
				} else {
					ck.HandleGetProfile(w, r)
				}
			case strings.HasSuffix(r.URL.Path, "/kyc/contact"):
				ck.HandleConfirmContact(w, r)
			case strings.HasSuffix(r.URL.Path, "/kyc/liveness/start"):
				ck.HandleStartLiveness(w, r)
			case strings.HasSuffix(r.URL.Path, "/kyc/liveness/complete"), strings.HasSuffix(r.URL.Path, "/kyc"):
				ck.HandleCompleteKYC(w, r)
			case strings.HasSuffix(r.URL.Path, "/kyc/status"):
				ck.HandleGetKYCStatus(w, r)
			case strings.HasSuffix(r.URL.Path, "/dashboard"):
				if deps.DashboardHandler != nil {
					deps.DashboardHandler.HandleCustomerDashboard(w, r)
				} else {
					writeJSON(w, http.StatusServiceUnavailable, map[string]any{"status": "error", "message": "dashboard not configured"})
				}
			case strings.HasSuffix(r.URL.Path, "/assets"):
				if deps.InstallationField != nil {
					deps.InstallationField.HandleCustomerAssets(w, r)
				} else {
					writeJSON(w, http.StatusServiceUnavailable, map[string]any{"status": "error", "message": "assets endpoint not configured"})
				}
			default:
				writeJSON(w, http.StatusNotFound, map[string]any{"status": "error", "message": "endpoint not found"})
			}
		}))
	}

	// --- Multi-Rail Webhooks, DVAs & Nigerian KYC Underwriting ---
	if deps.FintechHandler != nil {
		mux.HandleFunc("/api/v1/webhooks/", withCORS(deps.FintechHandler.HandleWebhook))
		mux.HandleFunc("/api/v1/kyc/verify", withCORS(deps.FintechHandler.HandleKYCVerify))
		mux.HandleFunc("/api/v1/contracts/provision-dva", withCORS(deps.FintechHandler.HandleProvisionDVA))
	}

	// --- Executive Admin Command, Field Commissioning & RMA Swaps ---
	if deps.AdminFieldHandler != nil {
		mux.HandleFunc("/api/v1/admin/fleet-overview", withCORS(deps.AdminFieldHandler.HandleFleetOverview))
		mux.HandleFunc("/api/v1/admin/rma-swap", withCORS(deps.AdminFieldHandler.HandleRMASwap))
		mux.HandleFunc("/api/v1/field/commission", withCORS(deps.AdminFieldHandler.HandleFieldCommission))
		mux.HandleFunc("/api/v1/field/telemetry-ingest", withCORS(deps.AdminFieldHandler.HandleTelemetryIngest))
	}
	if deps.GrowattCloudHandler != nil {
		mux.HandleFunc("/api/v1/admin/growatt-cloud-verify", withCORS(deps.GrowattCloudHandler.HandleVerify))
	}

	// --- Customer Portal VFS Aggregator, Analytics & LocalGridAgent AI Bridge ---
	if deps.DashboardHandler != nil {
		mux.HandleFunc("/api/v1/customer/dashboard/", withCORS(deps.DashboardHandler.HandleGetDashboard))
	}
	if deps.AnalyticsHandler != nil {
		mux.HandleFunc("/api/v1/customer/analytics/", withCORS(deps.AnalyticsHandler.HandleGetAnalytics))
	}
	if deps.AIAdvisorHandler != nil {
		mux.HandleFunc("/api/v1/customer/ai-advisor", withCORS(deps.AIAdvisorHandler.HandleChat))
		mux.HandleFunc("/api/v1/agent/chat", withCORS(deps.AIAdvisorHandler.HandleChat))
	}

	// --- Enterprise IAM, 2FA MFA & Password Recovery Routes ---
	if deps.OnboardingHandler != nil {
		oh := deps.OnboardingHandler
		mux.HandleFunc("/api/v1/auth/staff/apply", withCORS(oh.HandleApply))
		mux.HandleFunc("/api/v1/auth/staff/verify-email", withCORS(oh.HandleVerifyEmail))
		mux.HandleFunc("/api/v1/auth/staff/activate", withCORS(oh.HandleActivate))
		mux.HandleFunc("/api/v1/auth/login", withCORS(oh.HandleLogin))
		mux.HandleFunc("/api/v1/auth/verify-mfa", withCORS(oh.HandleVerifyMFA))
		mux.HandleFunc("/api/v1/auth/mfa/verify", withCORS(oh.HandleVerifyMFA))
		mux.HandleFunc("/api/v1/auth/resend-mfa-otp", withCORS(oh.HandleResendMFA))
		mux.HandleFunc("/api/v1/auth/mfa/resend", withCORS(oh.HandleResendMFA))
		mux.HandleFunc("/api/v1/auth/dev/latest-code", withCORS(oh.HandleDevLatestCode))
		mux.HandleFunc("/api/v1/auth/forgot-password", withCORS(oh.HandleForgotPassword))
		mux.HandleFunc("/api/v1/auth/reset-password", withCORS(oh.HandleResetPassword))
		mux.HandleFunc("/api/v1/auth/change-password", withCORS(oh.HandleChangePassword))
		mux.HandleFunc("/api/v1/auth/refresh", withCORS(oh.HandleRefresh))
		mux.HandleFunc("/api/v1/auth/sandbox-token", withCORS(oh.HandleSandboxToken))
		mux.HandleFunc("/api/v1/auth/sandbox-impersonate", withCORS(oh.HandleSandboxToken))

		if deps.AuthMiddleware != nil {
			am := deps.AuthMiddleware
			mux.HandleFunc("/api/v1/auth/me", withCORS(am.AuthenticateJWTFunc(oh.HandleMe)))
			mux.HandleFunc("/api/v1/admin/staff/review", withCORS(
				am.AuthenticateJWTFunc(am.RequirePermissionFunc(domain.PermStaffApprove, oh.HandleReview)),
			))
			mux.HandleFunc("/api/v1/admin/staff/invite", withCORS(
				am.AuthenticateJWTFunc(am.RequirePermissionFunc(domain.PermStaffInvite, oh.HandleDirectInvite)),
			))
		}
	}

	// --- 16-Step Solar Installation Pipeline Routes ---
	if deps.InstallationHandler != nil && deps.AuthMiddleware != nil {
		ih := deps.InstallationHandler
		am := deps.AuthMiddleware
		mux.HandleFunc("/api/v1/installations", withCORS(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodPost:
				am.AuthenticateJWTFunc(am.RequirePermissionFunc(domain.PermInstallationsCreate, ih.HandleCreateInstallation))(w, r)
			case http.MethodGet:
				am.AuthenticateJWTFunc(ih.HandleListInstallations)(w, r)
			default:
				writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"status": "error", "message": "method not allowed"})
			}
		}))
		mux.HandleFunc("/api/v1/installations/", withCORS(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodGet:
				am.AuthenticateJWTFunc(ih.HandleGetInstallation)(w, r)
			case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/transition"):
				am.AuthenticateJWTFunc(am.RequirePermissionFunc(domain.PermInstallationsUpdate, ih.HandleTransitionStatus))(w, r)
			default:
				writeJSON(w, http.StatusNotFound, map[string]any{"status": "error", "message": "endpoint not found"})
			}
		}))
	}

	// --- 13-Step Maintenance & After-Sales Lifecycle Routes ---
	if deps.MaintenanceHandler != nil && deps.AuthMiddleware != nil {
		mh := deps.MaintenanceHandler
		am := deps.AuthMiddleware
		mux.HandleFunc("/api/v1/maintenance/tickets", withCORS(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodPost:
				am.AuthenticateJWTFunc(mh.HandleReportFault)(w, r)
			case http.MethodGet:
				am.AuthenticateJWTFunc(mh.HandleListTickets)(w, r)
			default:
				writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"status": "error", "message": "method not allowed"})
			}
		}))
		mux.HandleFunc("/api/v1/maintenance/tickets/", withCORS(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodGet:
				am.AuthenticateJWTFunc(mh.HandleGetTicket)(w, r)
			case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/transition"):
				am.AuthenticateJWTFunc(am.RequirePermissionFunc(domain.PermMaintenanceUpdateStatus, mh.HandleTransitionStatus))(w, r)
			default:
				writeJSON(w, http.StatusNotFound, map[string]any{"status": "error", "message": "endpoint not found"})
			}
		}))
	}

	// --- Finance Invoicing & Payment Verification Routes ---
	if deps.FinanceHandler != nil && deps.AuthMiddleware != nil {
		fh := deps.FinanceHandler
		am := deps.AuthMiddleware
		mux.HandleFunc("/api/v1/finance/invoices", withCORS(
			am.AuthenticateJWTFunc(am.RequirePermissionFunc(domain.PermPaymentsView, fh.HandleListInvoices)),
		))
		mux.HandleFunc("/api/v1/finance/payments/queue", withCORS(
			am.AuthenticateJWTFunc(am.RequirePermissionFunc(domain.PermPaymentsVerify, fh.HandleGetVerificationQueue)),
		))
		mux.HandleFunc("/api/v1/finance/payments/record", withCORS(fh.HandleRecordPayment))
		mux.HandleFunc("/api/v1/finance/payments/", withCORS(
			am.AuthenticateJWTFunc(am.RequirePermissionFunc(domain.PermPaymentsVerify, func(w http.ResponseWriter, r *http.Request) {
				switch {
				case strings.HasSuffix(r.URL.Path, "/verify"):
					fh.HandleVerifyPayment(w, r)
				case strings.HasSuffix(r.URL.Path, "/reject"):
					fh.HandleRejectPayment(w, r)
				default:
					writeJSON(w, http.StatusNotFound, map[string]any{"status": "error", "message": "endpoint not found"})
				}
			})),
		))
	}

	// --- Field Engineer Installation Form Routes ---
	if deps.InstallationField != nil {
		ih := deps.InstallationField
		mux.HandleFunc("/api/v1/field/customers/lookup", withCORS(ih.HandleLookup))
		mux.HandleFunc("/api/v1/field/installations/", withCORS(func(w http.ResponseWriter, r *http.Request) {
			p := r.URL.Path
			switch {
			case strings.HasSuffix(p, "/schedule"):
				if deps.AuthMiddleware != nil {
					deps.AuthMiddleware.AuthenticateJWTFunc(ih.HandleSchedule)(w, r)
				} else {
					ih.HandleSchedule(w, r)
				}
			case strings.HasSuffix(p, "/approve-price"):
				if deps.AuthMiddleware != nil {
					deps.AuthMiddleware.AuthenticateJWTFunc(ih.HandleApprovePrice)(w, r)
				} else {
					ih.HandleApprovePrice(w, r)
				}
			case strings.HasSuffix(p, "/record"):
				if deps.AuthMiddleware != nil {
					deps.AuthMiddleware.AuthenticateJWTFunc(ih.HandleSubmitForm)(w, r)
				} else {
					ih.HandleSubmitForm(w, r)
				}
			default:
				ih.HandleGetInstallation(w, r)
			}
		}))
		if deps.CustomerKYCProfile != nil {
			// /customers/{ref}/assets is handled within the customers prefix below
		}
	}

	// --- Modular Go Template Web UI & Showroom (templates/ & static/) ---
	if deps.WebRenderer != nil {
		deps.WebRenderer.RegisterRoutes(mux)
	} else if deps.StaticDir != "" {
		fileServer := http.FileServer(http.Dir(deps.StaticDir))
		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, "/api/") {
				http.NotFound(w, r)
				return
			}
			if r.URL.Path == "/" || r.URL.Path == "/index.html" {
				w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
				w.Header().Set("Pragma", "no-cache")
				w.Header().Set("Expires", "0")
				http.ServeFile(w, r, filepath.Join(deps.StaticDir, "index.html"))
				return
			}
			fileServer.ServeHTTP(w, r)
		})
	}

	return mux
}

func withCORS(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Paystack-Signature, Monnify-Signature, X-OPay-Signature")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next(w, r)
	}
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
