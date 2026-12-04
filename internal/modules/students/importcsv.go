package students

import (
	"bytes"
	"encoding/csv"
	"errors"
	"io"
	"regexp"
	"strings"
	"time"
)

// maxImportRows caps one import (larger files: split them).
const maxImportRows = 2000

// importFields are the columns a student CSV can carry (canonical names).
var importFields = []string{
	"admission_no", "first_name", "last_name", "name", "dob", "gender", "blood_group", "national_id", "religion",
	"nationality", "admission_date", "category", "previous_school", "medical_notes", "address",
	"class", "section", "roll_no",
	"father_name", "father_phone", "father_email", "mother_name", "mother_phone", "mother_email",
	"guardian_name", "guardian_phone", "guardian_email", "guardian_relationship",
}

// headerAliases maps common spreadsheet headings (normalised) to canonical fields.
var headerAliases = map[string]string{
	"admission_number": "admission_no", "adm_no": "admission_no", "admission": "admission_no", "gr_no": "admission_no",
	"first": "first_name", "given_name": "first_name", "last": "last_name", "surname": "last_name",
	"family_name": "last_name", "student_name": "name", "full_name": "name",
	"date_of_birth": "dob", "birth_date": "dob", "birthdate": "dob", "sex": "gender", "blood": "blood_group",
	"cnic": "national_id", "b_form": "national_id", "class_name": "class", "grade": "class",
	"section_name": "section", "roll": "roll_no", "roll_number": "roll_no", "father": "father_name",
	"father_mobile": "father_phone", "mother": "mother_name", "mother_mobile": "mother_phone",
	"guardian": "guardian_name", "guardian_mobile": "guardian_phone", "relationship": "guardian_relationship",
	"previous_institution": "previous_school",
}

var nonWord = regexp.MustCompile(`[^a-z0-9]+`)

func normHeader(h string) string {
	return strings.Trim(nonWord.ReplaceAllString(strings.ToLower(strings.TrimSpace(h)), "_"), "_")
}

func isField(f string) bool {
	for _, x := range importFields {
		if x == f {
			return true
		}
	}
	return false
}

// csvTable is a parsed CSV: canonical field per column ("" = ignored) and the data rows keyed by field.
type csvTable struct {
	mapping map[string]string // original header → field
	ignored []string
	rows    []map[string]string
	lines   []int // CSV line number of each row (header = 1)
}

var (
	errCSVEmpty   = errors.New("the file has no data rows")
	errCSVTooBig  = errors.New("the file has more than 2000 rows; split it")
	errCSVHeaders = errors.New("the header row must include first_name (or name), dob and gender")
)

// parseCSV reads a student CSV. mapping (header → field) overrides the automatic header matching.
func parseCSV(data string, mapping map[string]string) (csvTable, error) {
	r := csv.NewReader(bytes.NewReader(bytes.TrimPrefix([]byte(data), []byte("\uFEFF"))))
	r.FieldsPerRecord = -1
	r.TrimLeadingSpace = true
	t := csvTable{mapping: map[string]string{}, ignored: []string{}}
	header, err := r.Read()
	if errors.Is(err, io.EOF) {
		return t, errCSVEmpty
	}
	if err != nil {
		return t, err
	}
	cols := make([]string, len(header))
	seen := map[string]bool{}
	for i, h := range header {
		f, ok := mapping[h]
		if !ok {
			f = normHeader(h)
			if a, ok := headerAliases[f]; ok {
				f = a
			}
		}
		if !isField(f) || seen[f] {
			if strings.TrimSpace(h) != "" {
				t.ignored = append(t.ignored, h)
			}
			continue
		}
		cols[i], seen[f] = f, true
		t.mapping[h] = f
	}
	if (!seen["first_name"] && !seen["name"]) || !seen["dob"] || !seen["gender"] {
		return t, errCSVHeaders
	}
	for {
		rec, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return t, err
		}
		line, _ := r.FieldPos(0)
		row := map[string]string{}
		for i, v := range rec {
			if i < len(cols) && cols[i] != "" {
				if v = strings.TrimSpace(v); v != "" {
					row[cols[i]] = v
				}
			}
		}
		if len(row) == 0 {
			continue // blank line
		}
		if len(t.rows) == maxImportRows {
			return t, errCSVTooBig
		}
		t.rows, t.lines = append(t.rows, row), append(t.lines, line)
	}
	if len(t.rows) == 0 {
		return t, errCSVEmpty
	}
	return t, nil
}

// normDate accepts YYYY-MM-DD, DD/MM/YYYY and DD-MM-YYYY (day first, as printed on school records).
func normDate(s string) string {
	for _, layout := range []string{time.DateOnly, "02/01/2006", "2/1/2006", "02-01-2006", "02.01.2006"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.Format(time.DateOnly)
		}
	}
	return s // left as is → reported by validation
}

func normGender(s string) string {
	switch strings.ToLower(s) {
	case "m", "male", "boy":
		return "male"
	case "f", "female", "girl":
		return "female"
	case "o", "other":
		return "other"
	}
	return strings.ToLower(s)
}

// splitName splits "Ali Raza Khan" into first "Ali Raza" and last "Khan".
func splitName(s string) (string, string) {
	s = strings.Join(strings.Fields(s), " ")
	if i := strings.LastIndexByte(s, ' '); i > 0 {
		return s[:i], s[i+1:]
	}
	return s, ""
}
