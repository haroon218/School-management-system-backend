// Package sms sends text messages. Real providers plug in behind Sender; until one is configured
// the app runs with Disabled (SMS is simply not offered) or Log (development).
package sms

import (
	"context"
	"log/slog"
	"sync"
)

// Sender sends one SMS and returns the provider's message reference.
type Sender interface {
	// Name is the provider name stored on each delivery ("" when disabled).
	Name() string
	Enabled() bool
	Send(ctx context.Context, to, text string) (ref string, err error)
}

// New picks a sender by provider name: "log" logs messages; anything else (or "") disables SMS.
func New(provider string, log *slog.Logger) Sender {
	if provider == "log" {
		return Log{L: log}
	}
	return Disabled{}
}

// Disabled is used when no SMS provider is configured.
type Disabled struct{}

func (Disabled) Name() string  { return "" }
func (Disabled) Enabled() bool { return false }
func (Disabled) Send(context.Context, string, string) (string, error) {
	return "", ErrDisabled
}

// ErrDisabled is returned by Disabled.Send.
var ErrDisabled = errDisabled{}

type errDisabled struct{}

func (errDisabled) Error() string { return "sms: no provider configured" }

// Log writes messages to the log (development).
type Log struct{ L *slog.Logger }

func (Log) Name() string  { return "log" }
func (Log) Enabled() bool { return true }
func (l Log) Send(ctx context.Context, to, text string) (string, error) {
	l.L.InfoContext(ctx, "sms (log sender)", "to", to, "text", text)
	return "", nil
}

// Fake records messages (tests).
type Fake struct {
	mu   sync.Mutex
	Sent []Message
}

// Message is one SMS captured by Fake.
type Message struct{ To, Text string }

func (*Fake) Name() string  { return "fake" }
func (*Fake) Enabled() bool { return true }
func (f *Fake) Send(_ context.Context, to, text string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Sent = append(f.Sent, Message{To: to, Text: text})
	return "fake-" + to, nil
}

// Messages returns a copy of what was sent.
func (f *Fake) Messages() []Message {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Message(nil), f.Sent...)
}
