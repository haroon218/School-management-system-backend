// Package customfields validates the extra fields a school defines for its records (D093). Definitions live in
// `custom_field_defs`; values in each record's `custom_fields` jsonb object, keyed by the definition's key.
//
// It is pure (no database), so every module that stores custom fields validates them the same way.
package customfields

import (
	"encoding/json"
	"fmt"
	"math"
	"net/mail"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
)

// Field types.
const (
	Text        = "text"
	Textarea    = "textarea"
	Number      = "number"
	Date        = "date"
	Select      = "select"
	Multiselect = "multiselect"
	Boolean     = "boolean"
	Phone       = "phone"
	Email       = "email"
)

// Types lists every field type, in the order the UI offers them.
var Types = []string{Text, Textarea, Number, Date, Select, Multiselect, Boolean, Phone, Email}

// Entities that take custom fields.
var Entities = []string{"student", "guardian", "employee"}

// Limits.
const (
	MaxPerEntity  = 50
	MaxOptions    = 100
	maxOptionLen  = 80
	maxTextLen    = 500
	maxLongLen    = 4000
	maxHelpLen    = 200
	maxLabelLen   = 60
	errPrefix     = "custom_fields."
	maxNumberAbs  = 1e12
	maxPhoneDigit = 15
)

var (
	keyRe   = regexp.MustCompile(`^[a-z][a-z0-9_]{1,39}$`)
	phoneRe = regexp.MustCompile(`^\+?[0-9 ()\-]{7,20}$`)
)

// Def is one field definition.
type Def struct {
	Key      string
	Label    string
	Type     string
	Options  []string
	Required bool
	Active   bool
	// InList: shown as a column in lists and exports.
	InList bool
}

// Spec is a definition as an admin submits it (create or update).
type Spec struct {
	Key     string
	Label   string
	Type    string
	Options []string
	Help    string
}

// CheckSpec validates a definition and returns it normalised (trimmed label/help/options, options only for
// choice types). Field errors use the request field names.
func CheckSpec(s Spec) (Spec, []apperr.FieldError) {
	var errs []apperr.FieldError
	add := func(f, c, m string) { errs = append(errs, apperr.FieldError{Field: f, Code: c, Message: m}) }

	s.Key = strings.TrimSpace(s.Key)
	if !keyRe.MatchString(s.Key) {
		add("key", "invalid", "Use 2–40 lowercase letters, digits or underscores, starting with a letter.")
	}
	s.Label = strings.TrimSpace(s.Label)
	if s.Label == "" || utf8.RuneCountInString(s.Label) > maxLabelLen {
		add("label", "invalid", fmt.Sprintf("Enter a label of up to %d characters.", maxLabelLen))
	}
	if !slices.Contains(Types, s.Type) {
		add("type", "invalid_option", "Choose a field type.")
	}
	s.Help = strings.TrimSpace(s.Help)
	if utf8.RuneCountInString(s.Help) > maxHelpLen {
		add("help", "too_long", fmt.Sprintf("Keep help text under %d characters.", maxHelpLen))
	}
	if s.Type == Select || s.Type == Multiselect {
		opts := make([]string, 0, len(s.Options))
		seen := map[string]bool{}
		for _, o := range s.Options {
			o = strings.TrimSpace(o)
			if o == "" {
				continue
			}
			if utf8.RuneCountInString(o) > maxOptionLen {
				add("options", "too_long", fmt.Sprintf("Each option can have up to %d characters.", maxOptionLen))
				break
			}
			if seen[strings.ToLower(o)] {
				add("options", "duplicate", fmt.Sprintf("“%s” is listed twice.", o))
				break
			}
			seen[strings.ToLower(o)] = true
			opts = append(opts, o)
		}
		switch {
		case len(opts) == 0:
			add("options", "required", "Add at least one option.")
		case len(opts) > MaxOptions:
			add("options", "too_many", fmt.Sprintf("Use at most %d options.", MaxOptions))
		}
		s.Options = opts
	} else {
		s.Options = []string{}
	}
	return s, errs
}

// Apply validates `patch` (the custom_fields object of a request) against the definitions and merges it onto
// `current` (the stored values). A null or empty value clears a field. On create every active required field must
// end up with a value; on update only fields the request touches are checked for "required", so adding a new
// required field never blocks editing old records. Keys with no definition are rejected; values of fields that
// were deactivated are kept.
//
// Field errors are named `custom_fields.<key>` and use the field's label.
func Apply(defs []Def, current, patch json.RawMessage, creating bool) ([]byte, []apperr.FieldError) {
	out := map[string]any{}
	if len(current) > 0 && string(current) != "null" {
		_ = json.Unmarshal(current, &out)
	}
	in := map[string]json.RawMessage{}
	var errs []apperr.FieldError
	if len(patch) > 0 && string(patch) != "null" {
		if err := json.Unmarshal(patch, &in); err != nil {
			return nil, []apperr.FieldError{{Field: "custom_fields", Code: "object", Message: "custom_fields must be an object."}}
		}
	}
	byKey := make(map[string]Def, len(defs))
	for _, d := range defs {
		byKey[d.Key] = d
	}
	keys := make([]string, 0, len(in))
	for k := range in {
		keys = append(keys, k)
	}
	slices.Sort(keys) // stable error order
	for _, k := range keys {
		d, ok := byKey[k]
		if !ok {
			errs = append(errs, apperr.FieldError{Field: errPrefix + k, Code: "unknown_field", Message: "This field doesn't exist any more."})
			continue
		}
		v, empty, fe := value(d, in[k])
		switch {
		case fe != nil:
			errs = append(errs, *fe)
		case empty:
			delete(out, k)
			if d.Required && d.Active {
				errs = append(errs, required(d))
			}
		default:
			out[k] = v
		}
	}
	if creating {
		for _, d := range defs {
			if _, touched := in[d.Key]; touched || !d.Required || !d.Active {
				continue
			}
			if _, has := out[d.Key]; !has {
				errs = append(errs, required(d))
			}
		}
	}
	if len(errs) > 0 {
		return nil, errs
	}
	b, _ := json.Marshal(out)
	return b, nil
}

func required(d Def) apperr.FieldError {
	return apperr.FieldError{Field: errPrefix + d.Key, Code: "required", Message: d.Label + " is required."}
}

// value parses one raw JSON value for a definition: (normalised value, empty?, error).
func value(d Def, raw json.RawMessage) (any, bool, *apperr.FieldError) {
	bad := func(code, msg string) (any, bool, *apperr.FieldError) {
		return nil, false, &apperr.FieldError{Field: errPrefix + d.Key, Code: code, Message: msg}
	}
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" || s == `""` || s == "[]" {
		return nil, true, nil
	}
	var str string
	isStr := json.Unmarshal(raw, &str) == nil
	if isStr {
		str = strings.TrimSpace(str)
		if str == "" {
			return nil, true, nil
		}
	}
	switch d.Type {
	case Text, Textarea:
		if !isStr {
			return bad("invalid", d.Label+" must be text.")
		}
		limit := maxTextLen
		if d.Type == Textarea {
			limit = maxLongLen
		}
		if utf8.RuneCountInString(str) > limit {
			return bad("too_long", fmt.Sprintf("%s can have up to %d characters.", d.Label, limit))
		}
		return str, false, nil
	case Number:
		var n float64
		if isStr {
			f, err := strconv.ParseFloat(str, 64)
			if err != nil {
				return bad("invalid_number", d.Label+" must be a number.")
			}
			n = f
		} else if json.Unmarshal(raw, &n) != nil {
			return bad("invalid_number", d.Label+" must be a number.")
		}
		if math.IsNaN(n) || math.IsInf(n, 0) || math.Abs(n) > maxNumberAbs {
			return bad("out_of_range", d.Label+" is too large.")
		}
		return n, false, nil
	case Date:
		if !isStr {
			return bad("invalid_date", d.Label+" must be a date.")
		}
		if _, err := time.Parse(time.DateOnly, str); err != nil {
			return bad("invalid_date", d.Label+" must be a date like 2026-01-31.")
		}
		return str, false, nil
	case Select:
		if !isStr || !slices.Contains(d.Options, str) {
			return bad("invalid_option", "Choose one of the options for "+d.Label+".")
		}
		return str, false, nil
	case Multiselect:
		var xs []string
		if json.Unmarshal(raw, &xs) != nil {
			return bad("invalid_option", d.Label+" must be a list of options.")
		}
		picked := make([]string, 0, len(xs))
		for _, x := range xs {
			x = strings.TrimSpace(x)
			if x == "" || slices.Contains(picked, x) {
				continue
			}
			if !slices.Contains(d.Options, x) {
				return bad("invalid_option", fmt.Sprintf("“%s” isn't an option for %s.", x, d.Label))
			}
			picked = append(picked, x)
		}
		if len(picked) == 0 {
			return nil, true, nil
		}
		return picked, false, nil
	case Boolean:
		var b bool
		if json.Unmarshal(raw, &b) != nil {
			if isStr && (str == "true" || str == "false") {
				return str == "true", false, nil
			}
			return bad("invalid_bool", d.Label+" must be yes or no.")
		}
		return b, false, nil
	case Phone:
		if !isStr || !phoneRe.MatchString(str) || digits(str) < 7 || digits(str) > maxPhoneDigit {
			return bad("invalid_phone", d.Label+" must be a phone number.")
		}
		return str, false, nil
	case Email:
		a, err := mail.ParseAddress(str)
		if !isStr || err != nil || a.Address != str || !strings.Contains(str, ".") {
			return bad("invalid_email", d.Label+" must be an email address.")
		}
		return strings.ToLower(str), false, nil
	}
	return bad("invalid", d.Label+" has an unknown type.")
}

func digits(s string) int {
	n := 0
	for _, r := range s {
		if r >= '0' && r <= '9' {
			n++
		}
	}
	return n
}

// TextOf renders a stored value for exports and reports ("Yes"/"No", lists joined with ", ").
func TextOf(d Def, v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case bool:
		if x {
			return "Yes"
		}
		return "No"
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case json.Number:
		return x.String()
	case string:
		return x
	case []any:
		parts := make([]string, 0, len(x))
		for _, p := range x {
			parts = append(parts, fmt.Sprint(p))
		}
		return strings.Join(parts, ", ")
	case []string:
		return strings.Join(x, ", ")
	}
	return fmt.Sprint(v)
}

// Filter turns list filters (field key → text from a query string) into a jsonb object for `custom_fields @>`.
// Choice lists match records that include the option; yes/no takes "true"/"false".
func Filter(defs []Def, in map[string]string) ([]byte, []apperr.FieldError) {
	out := map[string]any{}
	var errs []apperr.FieldError
	byKey := make(map[string]Def, len(defs))
	for _, d := range defs {
		byKey[d.Key] = d
	}
	for k, v := range in {
		d, ok := byKey[k]
		f := "cf." + k
		switch {
		case !ok:
			errs = append(errs, apperr.FieldError{Field: f, Code: "unknown_field", Message: "There's no custom field “" + k + "”."})
		case d.Type == Multiselect:
			out[k] = []string{v}
		case d.Type == Boolean:
			if v != "true" && v != "false" {
				errs = append(errs, apperr.FieldError{Field: f, Code: "invalid_bool", Message: d.Label + " takes true or false."})
				continue
			}
			out[k] = v == "true"
		case d.Type == Number:
			n, err := strconv.ParseFloat(v, 64)
			if err != nil {
				errs = append(errs, apperr.FieldError{Field: f, Code: "invalid_number", Message: d.Label + " must be a number."})
				continue
			}
			out[k] = n
		default:
			out[k] = v
		}
	}
	if len(errs) > 0 {
		return nil, errs
	}
	b, _ := json.Marshal(out)
	return b, nil
}
