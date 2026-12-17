package ports

import (
	"context"
	"time"
)

// EmailMessage is a provider-neutral outbound email payload.
type EmailMessage struct {
	ToEmail string
	Subject string
	HTML    string
	Text    string
}

// NotificationDispatcher isolates outbound email and SMS delivery providers.
// The current in-process adapter logs and records messages; a real provider
// (Brevo, Resend, ZeptoMail, Termii) can be swapped in without changing services.
type NotificationDispatcher interface {
	SendEmail(ctx context.Context, toEmail, subject, htmlBody, plainText string) error
	SendSMS(ctx context.Context, toPhone, message string) error
	GetRecentDispatches() []DispatchedMessage
}

// DispatchedMessage records an outbound email or SMS for auditing and verification.
type DispatchedMessage struct {
	Type      string    `json:"type"` // EMAIL or SMS
	Recipient string    `json:"recipient"`
	Subject   string    `json:"subject,omitempty"`
	Body      string    `json:"body"`
	SentAt    time.Time `json:"sent_at"`
}

// EmailSender is the minimal transactional-email port used by auth and billing flows.
type EmailSender interface {
	Send(ctx context.Context, msg EmailMessage) error
}
