// Package mailer sends transactional email. Phase 1 ships a log-only implementation;
// an SMTP/SES implementation plugs in behind the same interface (M12).
package mailer

import (
	"context"
	"log/slog"
)

// Message is a plain transactional email.
type Message struct {
	To      string
	Subject string
	Text    string
}

// Mailer sends messages.
type Mailer interface {
	Send(ctx context.Context, m Message) error
}

// Log writes emails to the log instead of sending them (development).
type Log struct{ L *slog.Logger }

// Send logs the message body (development only — may contain one-time links).
func (l Log) Send(ctx context.Context, m Message) error {
	l.L.InfoContext(ctx, "email (log mailer)", "to", m.To, "subject", m.Subject, "body", m.Text)
	return nil
}
