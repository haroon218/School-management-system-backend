package admissions

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
)

// Score is a test mark in hundredths, written in JSON as a number with at most two decimals (72.5).
type Score int32

var scoreRe = regexp.MustCompile(`^\d{1,5}(\.\d{1,2})?$`)

// MarshalJSON writes 7250 as 72.5 without float maths.
func (s Score) MarshalJSON() ([]byte, error) {
	whole, frac := int32(s)/100, int32(s)%100
	if frac == 0 {
		return []byte(strconv.Itoa(int(whole))), nil
	}
	return []byte(strings.TrimRight(fmt.Sprintf("%d.%02d", whole, frac), "0")), nil
}

// UnmarshalJSON reads a non-negative number with at most two decimals.
func (s *Score) UnmarshalJSON(b []byte) error {
	raw := strings.Trim(string(b), `"`)
	if !scoreRe.MatchString(raw) {
		return apperr.BadRequest("invalid_score", "A score is a number with at most two decimals.")
	}
	whole, frac, _ := strings.Cut(raw, ".")
	w, _ := strconv.Atoi(whole)
	f := 0
	if frac != "" {
		f, _ = strconv.Atoi((frac + "0")[:2])
	}
	*s = Score(w*100 + f)
	return nil
}

func scorePtr(v *int32) *Score {
	if v == nil {
		return nil
	}
	s := Score(*v)
	return &s
}
