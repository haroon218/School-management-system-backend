package httpx

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestSafeCell(t *testing.T) {
	for in, want := range map[string]string{
		"Ali":           "Ali",
		"=HYPERLINK(1)": "'=HYPERLINK(1)",
		"+92300":        "+92300",
		"+cmd":          "'+cmd",
		"-1250.50":      "-1250.50",
		"-x":            "'-x",
		"@SUM(A1)":      "'@SUM(A1)",
		"-":             "-",
		"=":             "'=",
		"":              "",
	} {
		require.Equal(t, want, SafeCell(in), in)
	}
}

func TestCSVMoney(t *testing.T) {
	require.Equal(t, "1250.50", CSVMoney(125050))
	require.Equal(t, "-0.05", CSVMoney(-5))
	require.Equal(t, "0.00", CSVMoney(0))
}

type row struct {
	id   uuid.UUID
	name string
}

// pager serves n rows in pages, like a keyset list.
func pager(n int) func(context.Context, PageParams) ([]row, ListMeta, error) {
	all := make([]row, n)
	for i := range all {
		all[i] = row{uuid.New(), "Row " + strings.Repeat("x", i%3)}
	}
	return func(_ context.Context, p PageParams) ([]row, ListMeta, error) {
		start := 0
		if p.Cursor != nil {
			for i, r := range all {
				if r.id == p.Cursor.ID {
					start = i + 1
				}
			}
		}
		end := min(start+p.Limit, n)
		meta := ListMeta{Limit: p.Limit}
		if end < n {
			meta.HasMore, meta.NextCursor = true, Cursor{ID: all[end-1].id}.Encode()
		}
		return all[start:end], meta, nil
	}
}

var cols = []Column[row]{{Header: "Name", Value: func(r row) string { return r.name }}}

func TestExportCSVWalksEveryPage(t *testing.T) {
	w := httptest.NewRecorder()
	ExportCSV(w, httptest.NewRequest("GET", "/x.csv", nil), "x.csv", cols, pager(250))
	require.Equal(t, 200, w.Code)
	require.Equal(t, `attachment; filename="x.csv"`, w.Header().Get("Content-Disposition"))
	body := w.Body.String()
	require.True(t, strings.HasPrefix(body, "\xef\xbb\xbfName\r\n"))
	require.Equal(t, 251, strings.Count(body, "\r\n"))
}

func TestExportCSVRefusesHugeExports(t *testing.T) {
	w := httptest.NewRecorder()
	ExportCSV(w, httptest.NewRequest("GET", "/x.csv", nil), "x.csv", cols, pager(ExportMaxRows+1))
	require.Equal(t, 422, w.Code)
	require.Contains(t, w.Body.String(), "export_too_large")
}
