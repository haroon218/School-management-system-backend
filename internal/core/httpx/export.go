package httpx

import (
	"bytes"
	"context"
	"encoding/csv"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
)

// ExportMaxRows caps a CSV export; a larger result asks the caller to narrow the filters.
const ExportMaxRows = 20_000

// Column is one CSV column: its header and how to render a row's cell.
type Column[T any] struct {
	Header string
	Value  func(T) string
}

// ExportCSV walks a keyset-paginated list (pages of MaxLimit, the list's own filters and scope) and sends it
// with SendCSV. More than ExportMaxRows rows is a 422.
func ExportCSV[T any](w http.ResponseWriter, r *http.Request, filename string, cols []Column[T],
	fetch func(ctx context.Context, page PageParams) ([]T, ListMeta, error)) {
	var items []T
	page := PageParams{Limit: MaxLimit}
	for {
		batch, meta, err := fetch(r.Context(), page)
		if err != nil {
			Error(w, r, err)
			return
		}
		items = append(items, batch...)
		if len(items) > ExportMaxRows {
			Error(w, r, apperr.Rule("export_too_large",
				fmt.Sprintf("More than %d rows match. Narrow the filters and export again.", ExportMaxRows)))
			return
		}
		if !meta.HasMore || meta.NextCursor == "" {
			break
		}
		if page.Cursor, err = DecodeCursor(meta.NextCursor); err != nil {
			Error(w, r, err)
			return
		}
	}

	rows := make([][]string, 0, len(items)+1)
	head := make([]string, len(cols))
	for i, c := range cols {
		head[i] = c.Header
	}
	rows = append(rows, head)
	for _, it := range items {
		row := make([]string, len(cols))
		for i, c := range cols {
			row[i] = c.Value(it)
		}
		rows = append(rows, row)
	}
	SendCSV(w, filename, rows)
}

// SendCSV writes rows (the first is the header) as a CSV attachment: UTF-8 with a BOM so spreadsheet apps read
// non-Latin text, CRLF line ends, and every cell passed through SafeCell.
func SendCSV(w http.ResponseWriter, filename string, rows [][]string) {
	var buf bytes.Buffer
	buf.WriteString("\xef\xbb\xbf") // UTF-8 BOM
	cw := csv.NewWriter(&buf)
	cw.UseCRLF = true
	for _, row := range rows {
		safe := make([]string, len(row))
		for i, c := range row {
			safe[i] = SafeCell(c)
		}
		_ = cw.Write(safe)
	}
	cw.Flush()
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(buf.Bytes())
}

// SafeCell stops spreadsheet formula injection: a cell starting with = + - @ (or a tab/CR) gets a leading
// apostrophe, except plain numbers such as -1250.50.
func SafeCell(s string) string {
	if len(s) < 2 && s != "=" && s != "@" {
		return s // "", "-" and "+" can't run anything
	}
	switch s[0] {
	case '=', '+', '-', '@', '\t', '\r':
		if _, err := strconv.ParseFloat(s, 64); err == nil && s[0] != '=' && s[0] != '@' {
			return s
		}
		return "'" + s
	}
	return s
}

// ExportName is "<base>-<YYYY-MM-DD>.csv" for today (UTC).
func ExportName(base string) string {
	return base + "-" + time.Now().UTC().Format(time.DateOnly) + ".csv"
}

// CSVMoney renders minor units (hundredths) as a plain decimal: 125050 → "1250.50".
func CSVMoney(minor int64) string {
	sign := ""
	if minor < 0 {
		sign, minor = "-", -minor
	}
	return fmt.Sprintf("%s%d.%02d", sign, minor/100, minor%100)
}

// CSVText renders an optional string.
func CSVText(s *string) string {
	if s == nil {
		return ""
	}
	return strings.TrimSpace(*s)
}
