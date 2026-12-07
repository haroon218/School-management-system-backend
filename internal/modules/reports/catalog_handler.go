package reports

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
	"github.com/haroon218/school-management-system-backend/internal/core/xlsx"
)

var reportIDRe = regexp.MustCompile(`^[a-z][a-z_]*\.[a-z][a-z_]*$`)

// reportID reads {id} and rejects anything that isn't a catalog id shape before it reaches the service.
func reportID(w http.ResponseWriter, r *http.Request) (string, bool) {
	id := chi.URLParam(r, "id")
	if !reportIDRe.MatchString(id) || len(id) > 64 {
		httpx.Error(w, r, errNoReport)
		return "", false
	}
	return id, true
}

func (h *handler) catalog(w http.ResponseWriter, r *http.Request) {
	httpx.JSON(w, http.StatusOK, h.svc.Catalog(auth.MustPrincipal(r.Context())))
}

func (h *handler) describe(w http.ResponseWriter, r *http.Request) {
	id, ok := reportID(w, r)
	if !ok {
		return
	}
	out, err := h.svc.Describe(r.Context(), auth.MustPrincipal(r.Context()), id, r.URL.Query())
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, out)
}

func (h *handler) run(w http.ResponseWriter, r *http.Request) {
	id, ok := reportID(w, r)
	if !ok {
		return
	}
	out, err := h.svc.Run(r.Context(), auth.MustPrincipal(r.Context()), id, r.URL.Query(), false)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, out)
}

// export sends the report as CSV (default) or Excel: every column, hidden ones too, plus a totals row.
func (h *handler) export(w http.ResponseWriter, r *http.Request) {
	id, ok := reportID(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	format := q.Get("format")
	if format == "" {
		format = "csv"
	}
	if format != "csv" && format != "xlsx" {
		httpx.Error(w, r, apperr.Validation([]apperr.FieldError{{Field: "format", Code: "invalid_option", Message: "Choose csv or xlsx."}}))
		return
	}
	res, err := h.svc.Run(r.Context(), auth.MustPrincipal(r.Context()), id, q, true)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	base := strings.ReplaceAll(res.ReportID, ".", "-") + "-" + res.GeneratedAt.Format("2006-01-02")
	header := make([]string, len(res.Columns))
	for i, c := range res.Columns {
		header[i] = c.Label
		if c.Type == CMoney && res.Currency != "" {
			header[i] += " (" + res.Currency + ")"
		}
	}
	if format == "csv" {
		rows := [][]string{header}
		for _, row := range res.Rows {
			line := make([]string, len(res.Columns))
			for i, c := range res.Columns {
				line[i] = cell(c, row[c.Key], res.Timezone)
			}
			rows = append(rows, line)
		}
		if res.Totals != nil {
			rows = append(rows, totalsLine(res, func(c Column, v any) string { return cell(c, toNumber(v), res.Timezone) }))
		}
		httpx.SendCSV(w, base+".csv", rows)
		return
	}
	widths := make([]int, len(res.Columns))
	for i, h := range header {
		widths[i] = len(h) + 2
	}
	rows := make([][]xlsx.Cell, 0, len(res.Rows)+1)
	for _, row := range res.Rows {
		line := make([]xlsx.Cell, len(res.Columns))
		for i, c := range res.Columns {
			line[i] = xcell(c, row[c.Key], res.Timezone)
			if n := len(line[i].Str); n+2 > widths[i] {
				widths[i] = n + 2
			}
		}
		rows = append(rows, line)
	}
	if res.Totals != nil {
		line := make([]xlsx.Cell, len(res.Columns))
		for i, c := range res.Columns {
			if v, ok := res.Totals[c.Key]; ok {
				line[i] = xcell(c, toNumber(v), res.Timezone)
			} else if i == 0 {
				line[i] = xlsx.T("Total")
			}
		}
		rows = append(rows, line)
	}
	var buf bytes.Buffer
	if err := xlsx.Write(&buf, res.Title, header, rows, widths); err != nil {
		httpx.Error(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.xlsx"`, base))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(buf.Bytes())
}

func totalsLine(res Result, render func(Column, any) string) []string {
	line := make([]string, len(res.Columns))
	for i, c := range res.Columns {
		if v, ok := res.Totals[c.Key]; ok {
			line[i] = render(c, v)
		} else if i == 0 {
			line[i] = "Total"
		}
	}
	return line
}

// toNumber turns a totals value (int64 or float64) into the json.Number rows carry.
func toNumber(v any) any {
	switch x := v.(type) {
	case int64:
		return json.Number(fmt.Sprint(x))
	case float64:
		return json.Number(fmt.Sprint(x))
	}
	return v
}

// xcell renders a value for Excel: numbers stay numbers (money in major units), the rest as text.
func xcell(c Column, v any, tz string) xlsx.Cell {
	if n, ok := v.(json.Number); ok {
		f, err := n.Float64()
		if err == nil {
			switch c.Type {
			case CMoney:
				return xlsx.A(f / 100)
			case CNumber, CPercent:
				return xlsx.N(f)
			}
		}
	}
	return xlsx.T(cell(c, v, tz))
}

func (h *handler) views(w http.ResponseWriter, r *http.Request) {
	id, ok := reportID(w, r)
	if !ok {
		return
	}
	out, err := h.svc.Views(r.Context(), auth.MustPrincipal(r.Context()), id)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, out)
}

func (h *handler) saveView(w http.ResponseWriter, r *http.Request) {
	id, ok := reportID(w, r)
	if !ok {
		return
	}
	var in SaveView
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.SaveView(r.Context(), auth.MustPrincipal(r.Context()), id, in)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, out)
}

func (h *handler) deleteView(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "viewID"))
	if err != nil {
		httpx.Error(w, r, errNoView)
		return
	}
	if err := h.svc.DeleteView(r.Context(), auth.MustPrincipal(r.Context()), id); err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.NoContent(w)
}
