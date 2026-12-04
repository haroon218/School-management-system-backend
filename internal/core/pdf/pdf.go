// Package pdf renders HTML to PDF with Gotenberg's headless Chromium (ARCHITECTURE: PDF).
package pdf

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"time"
)

// ErrDisabled is returned when no renderer is configured (GOTENBERG_URL unset).
var ErrDisabled = errors.New("pdf: rendering is not configured")

// Renderer turns a self-contained HTML document into a PDF.
type Renderer interface {
	HTML(ctx context.Context, html []byte) ([]byte, error)
}

// New returns a Gotenberg renderer for baseURL, or Disabled when it is empty.
func New(baseURL string) Renderer {
	if strings.TrimSpace(baseURL) == "" {
		return Disabled{}
	}
	return &Gotenberg{BaseURL: strings.TrimRight(baseURL, "/"), Client: &http.Client{Timeout: 60 * time.Second}}
}

// Disabled always fails with ErrDisabled.
type Disabled struct{}

// HTML implements Renderer.
func (Disabled) HTML(context.Context, []byte) ([]byte, error) { return nil, ErrDisabled }

// Gotenberg posts HTML to /forms/chromium/convert/html (A4, 10 mm margins, backgrounds printed).
type Gotenberg struct {
	BaseURL string
	Client  *http.Client
}

// HTML implements Renderer.
func (g *Gotenberg) HTML(ctx context.Context, html []byte) ([]byte, error) {
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	f, err := w.CreateFormFile("files", "index.html")
	if err != nil {
		return nil, err
	}
	if _, err := f.Write(html); err != nil {
		return nil, err
	}
	for k, v := range map[string]string{
		"paperWidth": "8.27", "paperHeight": "11.7", "marginTop": "0.4", "marginBottom": "0.4",
		"marginLeft": "0.4", "marginRight": "0.4", "printBackground": "true", "preferCssPageSize": "true",
	} {
		if err := w.WriteField(k, v); err != nil {
			return nil, err
		}
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.BaseURL+"/forms/chromium/convert/html", &body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	res, err := g.Client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("pdf: gotenberg: %w", err)
	}
	defer res.Body.Close()
	out, err := io.ReadAll(io.LimitReader(res.Body, 64<<20))
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("pdf: gotenberg returned %d: %.200s", res.StatusCode, out)
	}
	return out, nil
}

// Fake renders a placeholder PDF that embeds the HTML length; for tests.
type Fake struct{}

// HTML implements Renderer.
func (Fake) HTML(_ context.Context, html []byte) ([]byte, error) {
	return []byte(fmt.Sprintf("%%PDF-1.4\n%% fake %d bytes\n%s", len(html), html)), nil
}
