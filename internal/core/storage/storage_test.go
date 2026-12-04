package storage

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestS3Presign(t *testing.T) {
	s, err := New(Config{Endpoint: "localhost:9000", Region: "us-east-1", Bucket: "sms", AccessKey: "k", SecretKey: "s"})
	if err != nil {
		t.Fatal(err)
	}
	put, headers, err := s.PresignPut(context.Background(), "tenants/t/x.pdf", "application/pdf", time.Minute)
	if err != nil || !strings.HasPrefix(put, "http://localhost:9000/sms/tenants/t/x.pdf?") || !strings.Contains(put, "X-Amz-Signature=") ||
		headers["Content-Type"] != "application/pdf" {
		t.Fatalf("put: %s %v %v", put, headers, err)
	}
	get, err := s.PresignGet(context.Background(), "tenants/t/x.pdf", "Birth cert.pdf", time.Minute)
	if err != nil || !strings.Contains(get, "response-content-disposition=") {
		t.Fatalf("get: %s %v", get, err)
	}
}

func TestDisabledAndMemory(t *testing.T) {
	d, _ := New(Config{})
	if _, ok := d.(Disabled); !ok {
		t.Fatalf("want Disabled, got %T", d)
	}
	if _, err := d.Stat(context.Background(), "k"); !errors.Is(err, ErrDisabled) {
		t.Fatal(err)
	}
	m := NewMemory()
	if _, err := m.Stat(context.Background(), "k"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	m.Put("k", 42)
	if n, _ := m.Stat(context.Background(), "k"); n != 42 {
		t.Fatal(n)
	}
}
