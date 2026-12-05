package library

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
)

// Library catalog (M16, 4.1, D059).

const (
	permView   = "library.catalog.view"
	permManage = "library.catalog.manage"

	seqAccession = "accession"

	CopyAvailable = "available"
	CopyIssued    = "issued"
	CopyLost      = "lost"
	CopyDamaged   = "damaged"
	CopyWithdrawn = "withdrawn"

	maxCopiesAtOnce = 100
)

var (
	errBook            = apperr.NotFound("Book")
	errCopy            = apperr.NotFound("Copy")
	errDuplicateISBN   = apperr.Conflict("duplicate_isbn", "A book with this ISBN is already in the catalog.")
	errCopiesIssued    = apperr.Conflict("copies_issued", "Some copies of this book are issued; take them back first.")
	errCopyIssued      = apperr.Conflict("copy_issued", "This copy is issued or held for a reservation; its status changes at the desk.")
	errAccession       = apperr.Conflict("duplicate_accession", "This accession number is already used.")
	errBarcode         = apperr.Conflict("duplicate_barcode", "This barcode is already used by another copy.")
	errCopiesElsewhere = apperr.Conflict("copies_elsewhere", "Other branches hold copies of this book; ask a school-wide librarian to remove it.")
)

func fieldErr(field, code, msg string) error {
	return apperr.Validation([]apperr.FieldError{{Field: field, Code: code, Message: msg}})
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

// normalizeISBN strips spaces and hyphens and checks the ISBN-10 or ISBN-13 check digit.
func normalizeISBN(raw string) (string, bool) {
	var b strings.Builder
	for _, r := range strings.ToUpper(raw) {
		switch {
		case r >= '0' && r <= '9', r == 'X':
			b.WriteRune(r)
		case r == '-' || r == ' ':
		default:
			return "", false
		}
	}
	s := b.String()
	switch len(s) {
	case 10:
		sum := 0
		for i, r := range s {
			var d int
			switch {
			case r == 'X' && i == 9:
				d = 10
			case r >= '0' && r <= '9':
				d = int(r - '0')
			default:
				return "", false
			}
			sum += d * (10 - i)
		}
		return s, sum%11 == 0
	case 13:
		sum := 0
		for i, r := range s {
			if r < '0' || r > '9' {
				return "", false
			}
			d := int(r - '0')
			if i%2 == 1 {
				d *= 3
			}
			sum += d
		}
		return s, sum%10 == 0
	}
	return "", false
}

// cleanAuthors trims, drops blanks and duplicates (case-insensitive), keeping the order.
func cleanAuthors(in []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, a := range in {
		a = strings.Join(strings.Fields(a), " ")
		k := strings.ToLower(a)
		if a == "" || seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, a)
	}
	return out
}

// Date is a calendar date serialised as YYYY-MM-DD.
type Date struct{ time.Time }

// MarshalJSON writes YYYY-MM-DD or null.
func (d Date) MarshalJSON() ([]byte, error) {
	if d.IsZero() {
		return []byte("null"), nil
	}
	return json.Marshal(d.Format(time.DateOnly))
}

// BookSummary is a catalog row.
type BookSummary struct {
	ID          uuid.UUID `json:"id"`
	ISBN        *string   `json:"isbn"`
	Title       string    `json:"title"`
	Subtitle    *string   `json:"subtitle"`
	Authors     []string  `json:"authors"`
	Publisher   *string   `json:"publisher"`
	PublishYear *int16    `json:"publish_year"`
	Category    *string   `json:"category"`
	Language    *string   `json:"language"`
	Copies      int       `json:"copies"`
	Available   int       `json:"available"`
	CreatedAt   time.Time `json:"created_at"`
}

// Copy is one physical copy.
type Copy struct {
	ID          uuid.UUID `json:"id"`
	BookID      uuid.UUID `json:"book_id"`
	BranchID    uuid.UUID `json:"branch_id"`
	BranchName  string    `json:"branch_name"`
	AccessionNo string    `json:"accession_no"`
	Barcode     *string   `json:"barcode"`
	Rack        *string   `json:"rack"`
	Status      string    `json:"status"`
	PriceMinor  *int64    `json:"price_minor"`
	AcquiredOn  *Date     `json:"acquired_on"`
	Source      *string   `json:"source"`
	Notes       *string   `json:"notes"`
	CreatedAt   time.Time `json:"created_at"`
}

// Book is a title with its copies in the caller's branches.
type Book struct {
	BookSummary
	Edition       *string `json:"edition"`
	Description   *string `json:"description"`
	CreatedByName string  `json:"created_by_name"`
	CopyList      []Copy  `json:"copy_list"`
}

// CopyWithBook is what a scan at the desk finds.
type CopyWithBook struct {
	Copy
	Title   string   `json:"title"`
	Authors []string `json:"authors"`
}

type copiesRequest struct {
	BranchID     string   `json:"branch_id" validate:"required,uuid"`
	Count        int      `json:"count" validate:"omitempty,min=1,max=100"`
	AccessionNos []string `json:"accession_nos" validate:"max=100,dive,required,max=50"`
	Rack         *string  `json:"rack" validate:"omitempty,max=50"`
	PriceMinor   *int64   `json:"price_minor" validate:"omitempty,min=0"`
	AcquiredOn   *string  `json:"acquired_on" validate:"omitempty,datetime=2006-01-02"`
	Source       *string  `json:"source" validate:"omitempty,oneof=purchase donation other"`
}

type bookRequest struct {
	ISBN        *string        `json:"isbn" validate:"omitempty,max=20"`
	Title       string         `json:"title" validate:"required,max=300"`
	Subtitle    *string        `json:"subtitle" validate:"omitempty,max=300"`
	Authors     []string       `json:"authors" validate:"max=20,dive,max=200"`
	Publisher   *string        `json:"publisher" validate:"omitempty,max=200"`
	Edition     *string        `json:"edition" validate:"omitempty,max=50"`
	PublishYear *int           `json:"publish_year" validate:"omitempty,min=1400,max=2200"`
	Category    *string        `json:"category" validate:"omitempty,max=100"`
	Language    *string        `json:"language" validate:"omitempty,max=50"`
	Description *string        `json:"description" validate:"omitempty,max=4000"`
	Copies      *copiesRequest `json:"copies"`
}

type copyRequest struct {
	Barcode    *string `json:"barcode" validate:"omitempty,max=100"`
	Rack       *string `json:"rack" validate:"omitempty,max=50"`
	PriceMinor *int64  `json:"price_minor" validate:"omitempty,min=0"`
	AcquiredOn *string `json:"acquired_on" validate:"omitempty,datetime=2006-01-02"`
	Source     *string `json:"source" validate:"omitempty,oneof=purchase donation other"`
	Notes      *string `json:"notes" validate:"omitempty,max=1000"`
	Status     string  `json:"status" validate:"required,oneof=available lost damaged withdrawn issued on_hold"`
}
