package pdf

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGotenberg(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/forms/chromium/convert/html" {
			http.Error(w, "path", http.StatusNotFound)
			return
		}
		f, _, err := r.FormFile("files")
		if err != nil || r.FormValue("paperWidth") != "8.27" {
			http.Error(w, "form", http.StatusBadRequest)
			return
		}
		b, _ := io.ReadAll(f)
		_, _ = w.Write([]byte("%PDF " + string(b)))
	}))
	defer srv.Close()
	out, err := New(srv.URL+"/").HTML(context.Background(), []byte("<p>hi</p>"))
	if err != nil || string(out) != "%PDF <p>hi</p>" {
		t.Fatalf("got %q, %v", out, err)
	}
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer bad.Close()
	if _, err := New(bad.URL).HTML(context.Background(), nil); err == nil || !strings.Contains(err.Error(), "500") {
		t.Fatalf("want 500 error, got %v", err)
	}
	if _, err := New("").HTML(context.Background(), nil); !errors.Is(err, ErrDisabled) {
		t.Fatalf("disabled: %v", err)
	}
}
