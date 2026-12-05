package payroll

import (
	"bytes"
	"context"
	_ "embed"
	"html/template"
	"strconv"
	"strings"

	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// SlipDoc is the data for the payslip template: a page per payslip.
type SlipDoc struct {
	School   string
	Branch   string
	Phone    string
	Currency string
	Period   string
	Status   string
	PaidOn   string
	Slips    []Payslip
}

//go:embed payslip.html
var payslipHTML string

var payslipTmpl = template.Must(template.New("slip").Funcs(template.FuncMap{
	"money": func(cur string, v int64) string { return formatMinor(v, cur) },
	"days":  func(d Days) string { return HalvesLabel(int(d)) },
	"earnings": func(ls []Line) []Line {
		var out []Line
		for _, l := range ls {
			if l.Kind != "deduction" {
				out = append(out, l)
			}
		}
		return out
	},
	"deductions": func(ls []Line) []Line {
		var out []Line
		for _, l := range ls {
			if l.Kind == "deduction" {
				out = append(out, l)
			}
		}
		return out
	},
	"mode": func(m string) string {
		switch m {
		case "bank":
			return "Bank transfer"
		case "cheque":
			return "Cheque"
		}
		return "Cash"
	},
}).Parse(payslipHTML))

// RenderPayslips renders payslips as one HTML document.
func RenderPayslips(doc SlipDoc) ([]byte, error) {
	var b bytes.Buffer
	err := payslipTmpl.Execute(&b, doc)
	return b.Bytes(), err
}

func (s *Service) slipDoc(ctx context.Context, q *sqlc.Queries, p *auth.Principal, r sqlc.PrGetRunRow, slips []Payslip) (SlipDoc, error) {
	h, err := q.PrHeader(ctx, sqlc.PrHeaderParams{TenantID: p.TenantID, BranchID: r.BranchID})
	if err != nil {
		return SlipDoc{}, err
	}
	doc := SlipDoc{School: h.SchoolName, Branch: h.BranchName, Phone: h.Phone, Currency: h.Currency,
		Period: PeriodLabel(r.Period.Time), Status: r.Status, Slips: slips}
	if r.PaidOn.Valid {
		doc.PaidOn = r.PaidOn.Time.Format("2 Jan 2006")
	}
	return doc, nil
}

// formatMinor renders minor units for a document: "PKR 12,500" or "PKR 12,500.50".
func formatMinor(minor int64, currency string) string {
	neg := minor < 0
	if neg {
		minor = -minor
	}
	whole := strconv.FormatInt(minor/100, 10)
	var b strings.Builder
	for i, c := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	out := b.String()
	if f := minor % 100; f != 0 {
		out += "." + strconv.FormatInt(100+f, 10)[1:]
	}
	if neg {
		out = "-" + out
	}
	if currency != "" {
		out = currency + " " + out
	}
	return out
}
