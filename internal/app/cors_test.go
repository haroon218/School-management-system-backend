package app

import (
	"slices"
	"testing"

	"github.com/haroon218/school-management-system-backend/internal/core/config"
)

func TestCORSOriginsAddTheMobileApp(t *testing.T) {
	got := corsOrigins(config.Config{
		CORSAllowedOrigins: []string{"https://school.example.com", " https://localhost "},
		CORSNativeOrigins:  []string{"capacitor://localhost", "https://localhost", ""},
	})
	want := []string{"https://school.example.com", "https://localhost", "capacitor://localhost"}
	if !slices.Equal(got, want) {
		t.Fatalf("corsOrigins = %v, want %v", got, want)
	}
}

func TestCORSOriginsWithoutTheMobileApp(t *testing.T) {
	got := corsOrigins(config.Config{CORSAllowedOrigins: []string{"https://school.example.com"}})
	if !slices.Equal(got, []string{"https://school.example.com"}) {
		t.Fatalf("corsOrigins = %v", got)
	}
}
