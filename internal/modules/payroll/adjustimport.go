package payroll

import (
	"bytes"
	"context"
	"encoding/csv"
	"math"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/xlsx"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Importing one-time items from CSV or Excel (P1, D105). The file is only read; the client saves the records
// it returns with POST /payroll/runs/{id}/adjustments.

const maxImportBytes = 2 << 20

var errImportFile = apperr.Validation([]apperr.FieldError{{Field: "file", Code: "invalid",
	Message: "Upload a CSV or Excel (.xlsx) file with a header row."}})

// ImportRecord is a file row read into an item, with the employee's name for the preview.
type ImportRecord struct {
	AdjustmentInput
	EmployeeName string `json:"employee_name"`
	EmployeeCode string `json:"employee_code"`
	Row          int    `json:"row"`
}

// ImportProblem is a row that couldn't be read.
type ImportProblem struct {
	Row     int    `json:"row"` // 1-based, as in the file
	Message string `json:"message"`
}

// ImportPreview is what a file holds.
type ImportPreview struct {
	Records  []ImportRecord  `json:"records"`
	Problems []ImportProblem `json:"problems"`
	Columns  []string        `json:"columns"` // how each column was read, "ignored" when not used
}

// readSheet reads CSV (comma or semicolon) or .xlsx into rows.
func readSheet(data []byte) ([][]string, error) {
	if len(data) == 0 || len(data) > maxImportBytes {
		return nil, fieldErr("file", "size", "Upload a file of up to 2 MB.")
	}
	if bytes.HasPrefix(data, []byte("PK")) {
		rows, err := xlsx.Read(data)
		if err != nil {
			return nil, errImportFile
		}
		return rows, nil
	}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	r := csv.NewReader(bytes.NewReader(data))
	r.FieldsPerRecord = -1
	r.TrimLeadingSpace = true
	if first, _, _ := bytes.Cut(data, []byte("\n")); bytes.Count(first, []byte(";")) > bytes.Count(first, []byte(",")) {
		r.Comma = ';'
	}
	rows, err := r.ReadAll()
	if err != nil || len(rows) == 0 {
		return nil, errImportFile
	}
	return rows, nil
}

func importHeader(h string) string {
	h = strings.ToLower(strings.TrimSpace(h))
	h = strings.NewReplacer(".", "", "_", " ", "-", " ", "#", "no", "/", " ").Replace(h)
	switch strings.Join(strings.Fields(h), " ") {
	case "employee code", "emp code", "employee no", "employee id", "staff code", "staff id", "code", "emp id", "emp no":
		return "employee_code"
	case "type", "kind", "earning or deduction":
		return "kind"
	case "category", "head", "item":
		return "category"
	case "label", "description", "name on payslip", "title":
		return "label"
	case "amount", "value", "amount rs", "amount pkr":
		return "amount"
	case "taxable", "is taxable", "tax":
		return "taxable"
	case "note", "notes", "remarks", "comment", "reason":
		return "note"
	}
	return "ignored"
}

// parseMoney reads "5,000" or "1250.50" (major units) into minor units.
func parseMoney(s string) (int64, bool) {
	s = strings.NewReplacer(",", "", " ", "").Replace(strings.TrimSpace(s))
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || f > 1e9 {
		return 0, false
	}
	return int64(math.Round(f * 100)), true
}

func parseYes(s string) (bool, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "no", "n", "false", "0":
		return false, true
	case "yes", "y", "true", "1":
		return true, true
	}
	return false, false
}

// parseAdjustmentRows reads rows against the run's staff (by employee code).
func parseAdjustmentRows(rows [][]string, staff map[string]sqlc.PrRunEmployeesRow) ImportPreview {
	out := ImportPreview{Records: []ImportRecord{}, Problems: []ImportProblem{}}
	if len(rows) < 2 {
		out.Problems = append(out.Problems, ImportProblem{Row: 1, Message: "The file has a header row but no items."})
		return out
	}
	col := map[string]int{}
	out.Columns = make([]string, len(rows[0]))
	for i, h := range rows[0] {
		k := importHeader(h)
		if _, dup := col[k]; dup && k != "ignored" {
			k = "ignored"
		}
		out.Columns[i] = k
		if k != "ignored" {
			col[k] = i
		}
	}
	_, hasCode := col["employee_code"]
	_, hasAmount := col["amount"]
	_, hasCat := col["category"]
	_, hasKind := col["kind"]
	if !hasCode || !hasAmount || (!hasCat && !hasKind) {
		out.Problems = append(out.Problems, ImportProblem{Row: 1,
			Message: "The header needs employee code, amount, and a category or type column."})
		return out
	}
	cell := func(rec []string, k string) string {
		if i, ok := col[k]; ok && i < len(rec) {
			return strings.TrimSpace(rec[i])
		}
		return ""
	}
	for n, rec := range rows[1:] {
		row := n + 2
		blank := true
		for _, c := range rec {
			if strings.TrimSpace(c) != "" {
				blank = false
			}
		}
		if blank {
			continue
		}
		bad := func(msg string) { out.Problems = append(out.Problems, ImportProblem{Row: row, Message: msg}) }
		code := cell(rec, "employee_code")
		e, ok := staff[strings.ToLower(code)]
		if !ok {
			bad("No one with employee code “" + code + "” is on this run.")
			continue
		}
		cat := strings.ToLower(cell(rec, "category"))
		kind := strings.ToLower(cell(rec, "kind"))
		switch kind {
		case "e", "earning", "earnings", "addition", "add", "+":
			kind = "earning"
		case "d", "deduction", "deductions", "less", "-":
			kind = "deduction"
		case "":
			kind = kindOf(cat)
		default:
			bad("Type should be earning or deduction.")
			continue
		}
		if cat == "" {
			cat = "other"
		}
		if _, known := categoryLabels[cat]; !known || kind == "" || !validCategory(kind, cat) {
			bad("Use a category of bonus, arrears, allowance, overtime or other (earnings), or fine, recovery or other (deductions); “other” needs a type.")
			continue
		}
		amt, ok := parseMoney(cell(rec, "amount"))
		if !ok || amt <= 0 {
			bad("The amount should be a number above zero.")
			continue
		}
		tax, ok := parseYes(cell(rec, "taxable"))
		if !ok {
			bad("Taxable should be yes or no.")
			continue
		}
		label, note := cell(rec, "label"), cell(rec, "note")
		if len([]rune(label)) > 60 || len([]rune(note)) > 200 {
			bad("Keep the label to 60 characters and the note to 200.")
			continue
		}
		out.Records = append(out.Records, ImportRecord{Row: row, EmployeeName: e.FullName, EmployeeCode: e.EmployeeCode,
			AdjustmentInput: AdjustmentInput{EmployeeID: e.ID.String(), Kind: kind, Category: cat, Label: label,
				AmountMinor: amt, IsTaxable: tax && kind == "earning", Note: note}})
	}
	if len(out.Records)+len(out.Problems) == 0 {
		out.Problems = append(out.Problems, ImportProblem{Row: 1, Message: "The file has a header row but no items."})
	}
	return out
}

// ImportAdjustments reads a file of one-time items for a run; nothing is saved.
func (s *Service) ImportAdjustments(ctx context.Context, p *auth.Principal, runID uuid.UUID, data []byte) (ImportPreview, error) {
	rows, err := readSheet(data)
	if err != nil {
		return ImportPreview{}, err
	}
	var out ImportPreview
	err = s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		r, err := s.lockEditable(ctx, q, p, runID)
		if err != nil {
			return err
		}
		staff, err := runStaff(ctx, q, p.TenantID, r)
		if err != nil {
			return err
		}
		byCode := make(map[string]sqlc.PrRunEmployeesRow, len(staff))
		for _, e := range staff {
			byCode[strings.ToLower(e.EmployeeCode)] = e
		}
		out = parseAdjustmentRows(rows, byCode)
		return nil
	})
	return out, err
}

// AdjustmentTemplate is a CSV with the run's staff codes and names, ready to fill.
func (s *Service) AdjustmentTemplate(ctx context.Context, p *auth.Principal, runID uuid.UUID) ([]byte, string, error) {
	var buf bytes.Buffer
	var period string
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		r, err := s.loadRun(ctx, q, p, runID)
		if err != nil {
			return err
		}
		period = periodKey(r.Period.Time)
		staff, err := q.PrRunEmployees(ctx, sqlc.PrRunEmployeesParams{TenantID: p.TenantID, BranchID: r.BranchID,
			PeriodStart: pgDate(r.Period.Time), PeriodEnd: pgDate(r.Period.Time.AddDate(0, 1, -1))})
		if err != nil {
			return err
		}
		w := csv.NewWriter(&buf)
		_ = w.Write([]string{"employee_code", "employee_name", "type", "category", "label", "amount", "taxable", "note"})
		for _, e := range staff {
			_ = w.Write([]string{csvSafe(e.EmployeeCode), csvSafe(e.FullName), "", "", "", "", "", ""})
		}
		w.Flush()
		return w.Error()
	})
	return buf.Bytes(), "one-time-pay-" + period + ".csv", err
}
