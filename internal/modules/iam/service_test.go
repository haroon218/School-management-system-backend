package iam

import (
	"testing"

	"github.com/google/uuid"
)

func TestBranchScope(t *testing.T) {
	a, b := uuid.New(), uuid.New()
	tests := []struct {
		name   string
		scopes []*uuid.UUID
		want   int // number of branches; 0 = all branches
	}{
		{"no roles", nil, 0},
		{"tenant-wide role wins", []*uuid.UUID{&a, nil}, 0},
		{"single branch", []*uuid.UUID{&a}, 1},
		{"dedupes", []*uuid.UUID{&a, &b, &a}, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := branchScope(tt.scopes); len(got) != tt.want {
				t.Fatalf("branchScope() = %v, want %d branches", got, tt.want)
			}
		})
	}
}

func TestNormaliseLogin(t *testing.T) {
	if got := normaliseLogin("  Owner@Example.COM "); got != "owner@example.com" {
		t.Fatalf("email not normalised: %q", got)
	}
	if got := normaliseLogin(" +923001234567 "); got != "+923001234567" {
		t.Fatalf("phone not trimmed: %q", got)
	}
}

func TestOpaqueToken(t *testing.T) {
	tok, hash := newOpaqueToken()
	tok2, _ := newOpaqueToken()
	if len(tok) < 40 || tok == tok2 {
		t.Fatalf("weak or repeated token: %q", tok)
	}
	if string(hashToken(tok)) != string(hash) {
		t.Fatal("hash mismatch")
	}
}
