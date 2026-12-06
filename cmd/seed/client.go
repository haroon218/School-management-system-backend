package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// api is a small JSON client for the public HTTP API. It refreshes the access token on 401.
type api struct {
	base    string // e.g. https://host/api/v1
	access  string
	refresh string
	hc      *http.Client
	calls   int
}

// obj is a decoded JSON object.
type obj = map[string]any

type apiError struct {
	Method, Path string
	Status       int
	Body         string
}

func (e *apiError) Error() string {
	return fmt.Sprintf("%s %s → %d: %s", e.Method, e.Path, e.Status, e.Body)
}

func isStatus(err error, code int) bool {
	var ae *apiError
	return errors.As(err, &ae) && ae.Status == code
}

func newAPI(base string) *api {
	return &api{base: strings.TrimRight(base, "/"), hc: &http.Client{Timeout: 90 * time.Second}}
}

func (a *api) do(method, path string, body any) (json.RawMessage, error) {
	raw, err := a.once(method, path, body)
	if isStatus(err, http.StatusUnauthorized) && a.refresh != "" {
		if rerr := a.doRefresh(); rerr != nil {
			return nil, fmt.Errorf("refresh: %w (after %v)", rerr, err)
		}
		raw, err = a.once(method, path, body)
	}
	return raw, err
}

func (a *api) once(method, path string, body any) (json.RawMessage, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(b)
	}
	var lastErr error
	for attempt := 0; attempt < 4; attempt++ {
		if attempt > 0 {
			time.Sleep(time.Duration(attempt*attempt) * time.Second)
			if rd != nil {
				b, _ := json.Marshal(body)
				rd = bytes.NewReader(b)
			}
		}
		req, err := http.NewRequest(method, a.base+path, rd)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		req.Header.Set("X-Client-Type", "mobile") // refresh token in the body, not a cookie
		if a.access != "" {
			req.Header.Set("Authorization", "Bearer "+a.access)
		}
		a.calls++
		res, err := a.hc.Do(req)
		if err != nil {
			lastErr = err
			continue // network hiccup or a sleeping host waking up
		}
		b, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode == http.StatusTooManyRequests || res.StatusCode >= 502 {
			lastErr = &apiError{method, path, res.StatusCode, string(b)}
			time.Sleep(3 * time.Second)
			continue
		}
		if res.StatusCode >= 400 {
			return nil, &apiError{method, path, res.StatusCode, string(b)}
		}
		if len(b) == 0 {
			return nil, nil
		}
		var env struct {
			Data json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal(b, &env); err != nil || env.Data == nil {
			return b, nil
		}
		return env.Data, nil
	}
	return nil, lastErr
}

func (a *api) doRefresh() error {
	saved := a.access
	a.access = ""
	raw, err := a.once(http.MethodPost, "/auth/refresh", obj{"refresh_token": a.refresh})
	if err != nil {
		a.access = saved
		return err
	}
	return a.setTokens(raw)
}

func (a *api) setTokens(raw json.RawMessage) error {
	var t struct {
		Access  string `json:"access_token"`
		Refresh string `json:"refresh_token"`
	}
	if err := json.Unmarshal(raw, &t); err != nil || t.Access == "" {
		return fmt.Errorf("no access token in response: %s", truncate(string(raw), 200))
	}
	a.access = t.Access
	if t.Refresh != "" {
		a.refresh = t.Refresh
	}
	return nil
}

// Object helpers ---------------------------------------------------------------------------------

func (a *api) post(path string, body any) obj  { return must(a.object(http.MethodPost, path, body)) }
func (a *api) put(path string, body any) obj   { return must(a.object(http.MethodPut, path, body)) }
func (a *api) patch(path string, body any) obj { return must(a.object(http.MethodPatch, path, body)) }
func (a *api) get(path string) obj             { return must(a.object(http.MethodGet, path, nil)) }
func (a *api) list(path string) []obj          { return must(a.objects(path)) }
func (a *api) tryPost(path string, body any) obj {
	o, err := a.object(http.MethodPost, path, body)
	warn(err)
	return o
}

func (a *api) object(method, path string, body any) (obj, error) {
	raw, err := a.do(method, path, body)
	if err != nil {
		return nil, err
	}
	o := obj{}
	if len(raw) > 0 && raw[0] == '{' {
		if err := json.Unmarshal(raw, &o); err != nil {
			return nil, err
		}
	}
	return o, nil
}

func (a *api) objects(path string) ([]obj, error) {
	raw, err := a.do(http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	var out []obj
	if len(raw) > 0 && raw[0] == '[' {
		err = json.Unmarshal(raw, &out)
		return out, err
	}
	// Some lists come wrapped, e.g. {"items":[...]}
	var w map[string]json.RawMessage
	if json.Unmarshal(raw, &w) == nil {
		for _, k := range []string{"items", "rows", "data", "results"} {
			if v, ok := w[k]; ok && len(v) > 0 && v[0] == '[' {
				err = json.Unmarshal(v, &out)
				return out, err
			}
		}
	}
	return out, nil
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func warn(err error) {
	if err != nil {
		logf("  ! %v", truncateErr(err))
	}
}

func truncateErr(err error) string { return truncate(err.Error(), 400) }

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

func str(o obj, keys ...string) string {
	var cur any = o
	for _, k := range keys {
		m, ok := cur.(map[string]any)
		if !ok {
			return ""
		}
		cur = m[k]
	}
	switch v := cur.(type) {
	case string:
		return v
	case float64:
		return fmt.Sprintf("%.0f", v)
	case nil:
		return ""
	default:
		return fmt.Sprint(v)
	}
}

func num(o obj, key string) int64 {
	switch v := o[key].(type) {
	case float64:
		return int64(v)
	case string:
		var f float64
		fmt.Sscan(v, &f)
		return int64(f)
	}
	return 0
}

func arr(o obj, key string) []obj {
	xs, _ := o[key].([]any)
	out := make([]obj, 0, len(xs))
	for _, x := range xs {
		if m, ok := x.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

// ensure creates a record, or on 409 (already exists) returns the existing one with the same code or name.
func (a *api) ensure(path string, body obj) obj {
	o, err := a.object(http.MethodPost, path, body)
	if !isStatus(err, http.StatusConflict) {
		return must(o, err)
	}
	for _, x := range a.list(path) {
		if (body["code"] != nil && str(x, "code") == body["code"]) || (body["name"] != nil && str(x, "name") == body["name"]) {
			return x
		}
	}
	panic(err)
}
