// Package academics implements M03 Academic Structure: class levels, classes, sections, subjects,
// curriculum (class subjects + elective groups), houses and "clone from last year".
package academics

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
)

// marksPattern accepts 0–9999.99 with up to two decimals (numeric(6,2)).
var marksPattern = regexp.MustCompile(`^\d{1,4}(\.\d{1,2})?$`)

// parseMarks converts a JSON number to hundredths (exact, no floats). ok=false if malformed.
func parseMarks(n json.Number) (hundredths int64, ok bool) {
	s := string(n)
	if !marksPattern.MatchString(s) {
		return 0, false
	}
	whole, frac, _ := strings.Cut(s, ".")
	frac = (frac + "00")[:2]
	w, err1 := strconv.ParseInt(whole, 10, 64)
	f, err2 := strconv.ParseInt(frac, 10, 64)
	if err1 != nil || err2 != nil {
		return 0, false
	}
	return w*100 + f, true
}

// marksOut renders a numeric column read as text ("" = NULL) as a JSON number.
func marksOut(s string) *json.Number {
	if s == "" {
		return nil
	}
	n := json.Number(strings.TrimRight(strings.TrimRight(s, "0"), "."))
	if strings.Contains(s, ".") {
		return &n
	}
	n = json.Number(s)
	return &n
}

// normCode upper-cases a code and turns spaces/hyphens into underscores.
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
