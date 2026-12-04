// Package fees implements M07 Fees & Billing. 1.11: fee heads, fee structures (+ lines) and installment plans.
package fees

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
)

// frequencies a fee head / line can have, with how many times a year each is charged (term = per term).
var frequencies = map[string]int{"one_time": 1, "monthly": 12, "quarterly": 4, "term": 0, "yearly": 1}

// defaultHeads are offered by POST /fee-heads/defaults.
var defaultHeads = []struct{ code, name, freq string }{
	{"TUITION", "Tuition fee", "monthly"},
	{"ADMISSION", "Admission fee", "one_time"},
	{"ANNUAL", "Annual charges", "yearly"},
	{"EXAM", "Examination fee", "term"},
	{"LAB", "Lab fee", "yearly"},
	{"COMPUTER", "Computer fee", "monthly"},
	{"TRANSPORT", "Transport fee", "monthly"},
	{"SECURITY", "Security deposit", "one_time"},
	{"MISC", "Miscellaneous", "one_time"},
}

func fieldErr(field, code, msg string) error {
	return apperr.Validation([]apperr.FieldError{{Field: field, Code: code, Message: msg}})
}

func normCode(s string) string {
	s = strings.ToUpper(strings.TrimSpace(s))
	return strings.NewReplacer(" ", "_", "-", "_").Replace(s)
}

func trimPtr(s *string) *string {
	if s == nil {
		return nil
	}
	t := strings.TrimSpace(*s)
	if t == "" {
		return nil
	}
	return &t
}

func optUUID(field string, s *string) (*uuid.UUID, error) {
	if s == nil || *s == "" {
		return nil, nil
	}
	id, err := uuid.Parse(*s)
	if err != nil {
		return nil, fieldErr(field, "uuid", "Must be a UUID.")
	}
	return &id, nil
}

// Date is a calendar date serialised as YYYY-MM-DD.
type Date struct{ time.Time }

// MarshalJSON writes YYYY-MM-DD.
func (d Date) MarshalJSON() ([]byte, error) { return json.Marshal(d.Format(time.DateOnly)) }

var percentRe = regexp.MustCompile(`^\d{1,3}(\.\d{1,2})?$`)

// parsePercent reads a JSON number like 25 or 33.33 as hundredths of a percent (2500, 3333). No floats.
func parsePercent(n json.Number) (int64, bool) {
	s := n.String()
	if !percentRe.MatchString(s) {
		return 0, false
	}
	whole, frac, _ := strings.Cut(s, ".")
	frac = (frac + "00")[:2]
	w, _ := strconv.ParseInt(whole, 10, 64)
	f, _ := strconv.ParseInt(frac, 10, 64)
	v := w*100 + f
	return v, v > 0 && v <= 10000
}

// percentNumber renders hundredths of a percent as a JSON number (2500 → 25, 3333 → 33.33).
func percentNumber(h int64) json.Number {
	if h%100 == 0 {
		return json.Number(strconv.FormatInt(h/100, 10))
	}
	s := strconv.FormatInt(h/100, 10) + "." + strings.TrimRight(strconv.FormatInt(100+h%100, 10)[1:], "0")
	return json.Number(s)
}

// split divides total by shares (hundredths of a percent summing to 10000). Each part is floored; the remainder
// goes to the last part so the parts always add up to total exactly.
func split(total int64, shares []int64) []int64 {
	out := make([]int64, len(shares))
	var used int64
	for i, sh := range shares {
		if i == len(shares)-1 {
			out[i] = total - used
			break
		}
		out[i] = total * sh / 10000
		used += out[i]
	}
	return out
}
