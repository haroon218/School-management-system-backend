package mailer

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/mail"
	"time"
)

// Brevo sends mail through Brevo's HTTPS API (free tier: 300 emails a day; only the sender address needs
// verifying). Useful where outbound SMTP ports are blocked, as on some free hosting plans.
type Brevo struct {
	APIKey string
	From   string // "EDVORA <you@example.com>" — a sender verified in Brevo
	Client *http.Client
	// Endpoint overrides the API URL (tests).
	Endpoint string
}

// Send delivers one plain-text message.
func (b Brevo) Send(ctx context.Context, m Message) error {
	from, err := mail.ParseAddress(b.From)
	if err != nil {
		return fmt.Errorf("mailer: bad from address: %w", err)
	}
	body, _ := json.Marshal(map[string]any{
		"sender":      map[string]string{"email": from.Address, "name": from.Name},
		"to":          []map[string]string{{"email": m.To}},
		"subject":     m.Subject,
		"textContent": m.Text,
	})
	url := b.Endpoint
	if url == "" {
		url = "https://api.brevo.com/v3/smtp/email"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("api-key", b.APIKey)
	hc := b.Client
	if hc == nil {
		hc = &http.Client{Timeout: 20 * time.Second}
	}
	res, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("mailer: brevo: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 500))
		return fmt.Errorf("mailer: brevo: %d %s", res.StatusCode, msg)
	}
	return nil
}
