package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// sqlDB is the little the seed needs from the owner database: run a statement, or read one text value.
type sqlDB interface {
	exec(ctx context.Context, q string, args ...any) error
	text(ctx context.Context, q string, args ...any) (string, error)
	close(ctx context.Context)
}

// openDB connects over the Postgres protocol, or — with -db-http — over Neon's HTTPS SQL endpoint, for networks
// where port 5432 is blocked but HTTPS is not.
func openDB(ctx context.Context, dsn string, overHTTP bool) (sqlDB, error) {
	if overHTTP {
		u, err := url.Parse(dsn)
		if err != nil || u.Host == "" {
			return nil, fmt.Errorf("bad -db URL")
		}
		return &httpDB{endpoint: "https://" + u.Hostname() + "/sql", dsn: dsn, hc: &http.Client{Timeout: 60 * time.Second}}, nil
	}
	c, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return nil, err
	}
	return pgxDB{c}, nil
}

type pgxDB struct{ c *pgx.Conn }

func (d pgxDB) exec(ctx context.Context, q string, args ...any) error {
	_, err := d.c.Exec(ctx, q, args...)
	return err
}

func (d pgxDB) text(ctx context.Context, q string, args ...any) (string, error) {
	var s string
	err := d.c.QueryRow(ctx, q, args...).Scan(&s)
	return s, err
}

func (d pgxDB) close(ctx context.Context) { d.c.Close(ctx) }

// httpDB speaks Neon's serverless HTTP protocol (what @neondatabase/serverless uses): one statement per request.
type httpDB struct {
	endpoint, dsn string
	hc            *http.Client
}

func (d *httpDB) query(ctx context.Context, q string, args []any) ([][]any, error) {
	params := make([]any, len(args))
	for i, a := range args {
		params[i] = fmt.Sprint(a)
	}
	body, _ := json.Marshal(map[string]any{"query": q, "params": params})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Neon-Connection-String", d.dsn)
	req.Header.Set("Neon-Raw-Text-Output", "true")
	req.Header.Set("Neon-Array-Mode", "true")
	res, err := d.hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("sql over https: %d %s", res.StatusCode, strings.TrimSpace(truncate(string(b), 300)))
	}
	var out struct {
		Rows [][]any `json:"rows"`
	}
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	return out.Rows, nil
}

func (d *httpDB) exec(ctx context.Context, q string, args ...any) error {
	_, err := d.query(ctx, q, args)
	return err
}

func (d *httpDB) text(ctx context.Context, q string, args ...any) (string, error) {
	rows, err := d.query(ctx, q, args)
	if err != nil {
		return "", err
	}
	if len(rows) == 0 || len(rows[0]) == 0 {
		return "", pgx.ErrNoRows
	}
	return fmt.Sprint(rows[0][0]), nil
}

func (d *httpDB) close(context.Context) {}
