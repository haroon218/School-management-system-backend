package mailer

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"strings"
	"testing"
)

func TestBuildMessage(t *testing.T) {
	from, _ := mail.ParseAddress("EDVORA <no-reply@edvora.example>")
	to, _ := mail.ParseAddress("teacher@school.example")
	raw := string(buildMessage(from, to, Message{Subject: "Welcome — join Al-Noor", Text: "Hi\nOpen this link"}))
	for _, want := range []string{"From: \"EDVORA\" <no-reply@edvora.example>", "To: <teacher@school.example>",
		"Subject: =?utf-8?q?", "Content-Type: text/plain; charset=UTF-8", "Message-ID: <", "@edvora.example>", "Hi\r\nOpen this link"} {
		if !strings.Contains(raw, want) {
			t.Errorf("message lacks %q:\n%s", want, raw)
		}
	}
}

func TestBrevoSend(t *testing.T) {
	var got map[string]any
	var key string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key = r.Header.Get("api-key")
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &got)
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()
	err := Brevo{APIKey: "k", From: "EDVORA <me@example.com>", Endpoint: srv.URL}.Send(context.Background(),
		Message{To: "a@b.example", Subject: "S", Text: "T"})
	if err != nil {
		t.Fatal(err)
	}
	if key != "k" || got["subject"] != "S" || got["textContent"] != "T" {
		t.Fatalf("unexpected request: key=%q body=%v", key, got)
	}
	if s := got["sender"].(map[string]any); s["email"] != "me@example.com" || s["name"] != "EDVORA" {
		t.Fatalf("sender = %v", s)
	}
}

func TestBrevoError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"message":"unauthorized"}`, http.StatusUnauthorized)
	}))
	defer srv.Close()
	err := Brevo{APIKey: "bad", From: "me@example.com", Endpoint: srv.URL}.Send(context.Background(), Message{To: "a@b.example"})
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("want a 401 error, got %v", err)
	}
}
