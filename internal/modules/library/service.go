package library

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/clock"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Numbers is what the library needs from School Setup's number sequences (adapted in internal/app).
type Numbers interface {
	NextNumber(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, kind string, branchID *uuid.UUID) (string, error)
}

// Service is the library.
type Service struct {
	db      *pgxpool.Pool
	clock   clock.Clock
	numbers Numbers
	fees    Fees
}

func (s *Service) tx(ctx context.Context, p *auth.Principal, fn func(context.Context, pgx.Tx, *sqlc.Queries) error) error {
	return database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		return fn(ctx, tx, sqlc.New(tx))
	})
}

func (s *Service) audit(ctx context.Context, tx pgx.Tx, p *auth.Principal, entity, action string, id uuid.UUID,
	branchID *uuid.UUID, before, after any, m audit.Meta) error {
	return audit.Write(ctx, tx, audit.Entry{TenantID: p.TenantID, ActorID: &p.UserID, Action: action, EntityType: entity,
		EntityID: &id, BranchID: branchID, Before: before, After: after}, m)
}

func dateOf(d pgtype.Date) *Date {
	if !d.Valid {
		return nil
	}
	return &Date{d.Time}
}

func pgDate(s *string) (pgtype.Date, error) {
	if s == nil || *s == "" {
		return pgtype.Date{}, nil
	}
	t, err := time.Parse(time.DateOnly, *s)
	if err != nil {
		return pgtype.Date{}, err
	}
	return pgtype.Date{Time: t, Valid: true}, nil
}

func copyOf(r sqlc.LbCopiesRow) Copy {
	return Copy{ID: r.ID, BookID: r.BookID, BranchID: r.BranchID, BranchName: r.BranchName, AccessionNo: r.AccessionNo,
		Barcode: r.Barcode, Rack: r.Rack, Status: r.Status, PriceMinor: r.PriceMinor, AcquiredOn: dateOf(r.AcquiredOn),
		Source: r.Source, Notes: r.Notes, CreatedAt: r.CreatedAt}
}

// ── Catalog ──

// Filter narrows the catalog.
type Filter struct {
	Q, Category string
	BranchID    *uuid.UUID
}

// Books lists titles, newest first, with copy counts in the caller's branches.
func (s *Service) Books(ctx context.Context, p *auth.Principal, f Filter, page httpx.PageParams) ([]BookSummary, httpx.ListMeta, error) {
	arg := sqlc.LbBookListParams{TenantID: p.TenantID, BranchIds: p.BranchIDs, BranchID: f.BranchID,
		Lim: int32(page.Limit + 1)} //nolint:gosec // ≤ 101
	if q := strings.TrimSpace(f.Q); q != "" {
		arg.Q = &q
	}
	if c := strings.TrimSpace(f.Category); c != "" {
		arg.Category = &c
	}
	if page.Cursor != nil {
		arg.CursorAt, arg.CursorID = &page.Cursor.T, &page.Cursor.ID
	}
	out := []BookSummary{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.LbBookList(ctx, arg)
		for _, r := range rows {
			out = append(out, BookSummary{ID: r.ID, ISBN: r.Isbn, Title: r.Title, Subtitle: r.Subtitle, Authors: r.Authors,
				Publisher: r.Publisher, PublishYear: r.PublishYear, Category: r.Category, Language: r.Language,
				Copies: int(r.Copies), Available: int(r.Available), CreatedAt: r.CreatedAt})
		}
		return err
	})
	if err != nil {
		return nil, httpx.ListMeta{}, err
	}
	meta := httpx.ListMeta{Limit: page.Limit}
	if len(out) > page.Limit {
		out = out[:page.Limit]
		last := out[len(out)-1]
		meta.HasMore, meta.NextCursor = true, httpx.Cursor{T: last.CreatedAt, ID: last.ID}.Encode()
	}
	return out, meta, nil
}

// Categories lists the categories in use, for suggestions.
func (s *Service) Categories(ctx context.Context, p *auth.Principal) ([]string, error) {
	out := []string{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.LbCategories(ctx, p.TenantID)
		out = append(out, rows...)
		return err
	})
	return out, err
}

func (s *Service) book(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (Book, error) {
	r, err := q.LbBook(ctx, sqlc.LbBookParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) {
		return Book{}, errBook
	}
	if err != nil {
		return Book{}, err
	}
	rows, err := q.LbCopies(ctx, sqlc.LbCopiesParams{TenantID: p.TenantID, BookID: id, BranchIds: p.BranchIDs})
	if err != nil {
		return Book{}, err
	}
	b := Book{BookSummary: BookSummary{ID: r.ID, ISBN: r.Isbn, Title: r.Title, Subtitle: r.Subtitle, Authors: r.Authors,
		Publisher: r.Publisher, PublishYear: r.PublishYear, Category: r.Category, Language: r.Language, CreatedAt: r.CreatedAt},
		Edition: r.Edition, Description: r.Description, CreatedByName: r.CreatedByName, CopyList: []Copy{}}
	for _, c := range rows {
		b.CopyList = append(b.CopyList, copyOf(c))
		if c.Status != CopyWithdrawn {
			b.Copies++
		}
		if c.Status == CopyAvailable {
			b.Available++
		}
	}
	return b, nil
}

// Book returns a title with its copies in the caller's branches.
func (s *Service) Book(ctx context.Context, p *auth.Principal, id uuid.UUID) (Book, error) {
	var out Book
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		var err error
		out, err = s.book(ctx, q, p, id)
		return err
	})
	return out, err
}

type parsedBook struct {
	isbn, subtitle, publisher, edition, category, language, description *string
	title                                                               string
	authors                                                             []string
	year                                                                *int16
}

func parseBook(in bookRequest) (parsedBook, error) {
	b := parsedBook{title: strings.Join(strings.Fields(in.Title), " "), authors: cleanAuthors(in.Authors),
		subtitle: trimPtr(in.Subtitle), publisher: trimPtr(in.Publisher), edition: trimPtr(in.Edition),
		category: trimPtr(in.Category), language: trimPtr(in.Language), description: trimPtr(in.Description)}
	if b.title == "" {
		return b, fieldErr("title", "required", "Enter the title.")
	}
	if raw := trimPtr(in.ISBN); raw != nil {
		isbn, ok := normalizeISBN(*raw)
		if !ok {
			return b, fieldErr("isbn", "isbn", "This isn't a valid ISBN-10 or ISBN-13.")
		}
		b.isbn = &isbn
	}
	if in.PublishYear != nil {
		y := int16(*in.PublishYear) //nolint:gosec // validated 1400..2200
		b.year = &y
	}
	return b, nil
}

func (s *Service) isbnFree(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID, isbn *string, except *uuid.UUID) error {
	if isbn == nil {
		return nil
	}
	taken, err := q.LbIsbnTaken(ctx, sqlc.LbIsbnTakenParams{TenantID: tenantID, Isbn: isbn, ExceptID: except})
	if err != nil {
		return err
	}
	if taken {
		return errDuplicateISBN
	}
	return nil
}

// addCopies adds copies to a branch: the given accession numbers, or count numbers from the branch's sequence.
func (s *Service) addCopies(ctx context.Context, q *sqlc.Queries, tx pgx.Tx, p *auth.Principal, bookID uuid.UUID, in copiesRequest) ([]uuid.UUID, uuid.UUID, error) {
	branchID := uuid.MustParse(in.BranchID)
	if !p.CanAccessBranch(branchID) {
		return nil, branchID, fieldErr("copies.branch_id", "not_found", "Choose a branch.")
	}
	if ok, err := q.LbBranchExists(ctx, sqlc.LbBranchExistsParams{TenantID: p.TenantID, ID: branchID}); err != nil {
		return nil, branchID, err
	} else if !ok {
		return nil, branchID, fieldErr("copies.branch_id", "not_found", "Choose a branch.")
	}
	acquired, err := pgDate(in.AcquiredOn)
	if err != nil {
		return nil, branchID, fieldErr("copies.acquired_on", "date", "Must be a date (YYYY-MM-DD).")
	}
	numbers := []string{}
	seen := map[string]bool{}
	for _, a := range in.AccessionNos {
		a = strings.TrimSpace(a)
		if a == "" {
			continue
		}
		if seen[strings.ToUpper(a)] {
			return nil, branchID, fieldErr("copies.accession_nos", "duplicate", "Each accession number must be different.")
		}
		seen[strings.ToUpper(a)] = true
		taken, err := q.LbAccessionTaken(ctx, sqlc.LbAccessionTakenParams{TenantID: p.TenantID, AccessionNo: a})
		if err != nil {
			return nil, branchID, err
		}
		if taken {
			return nil, branchID, errAccession
		}
		numbers = append(numbers, a)
	}
	if len(numbers) == 0 {
		n := max(in.Count, 1)
		for range n {
			a, err := s.numbers.NextNumber(ctx, tx, p.TenantID, seqAccession, &branchID)
			if err != nil {
				return nil, branchID, err
			}
			numbers = append(numbers, a)
		}
	}
	if len(numbers) > maxCopiesAtOnce {
		return nil, branchID, fieldErr("copies.count", "max", "Add at most 100 copies at a time.")
	}
	ids := make([]uuid.UUID, 0, len(numbers))
	for _, a := range numbers {
		id := uuid.Must(uuid.NewV7())
		if err := q.LbInsertCopy(ctx, sqlc.LbInsertCopyParams{ID: id, TenantID: p.TenantID, BookID: bookID, BranchID: branchID,
			AccessionNo: a, Rack: trimPtr(in.Rack), PriceMinor: in.PriceMinor, AcquiredOn: acquired, Source: in.Source,
			CreatedBy: &p.UserID}); err != nil {
			return nil, branchID, err
		}
		ids = append(ids, id)
	}
	return ids, branchID, nil
}

// CreateBook adds a title, optionally with copies in one branch.
func (s *Service) CreateBook(ctx context.Context, p *auth.Principal, in bookRequest, m audit.Meta) (Book, error) {
	b, err := parseBook(in)
	if err != nil {
		return Book{}, err
	}
	var out Book
	err = s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		if err := s.isbnFree(ctx, q, p.TenantID, b.isbn, nil); err != nil {
			return err
		}
		id := uuid.Must(uuid.NewV7())
		if err := q.LbInsertBook(ctx, sqlc.LbInsertBookParams{ID: id, TenantID: p.TenantID, Isbn: b.isbn, Title: b.title,
			Subtitle: b.subtitle, Authors: b.authors, Publisher: b.publisher, Edition: b.edition, PublishYear: b.year,
			Category: b.category, Language: b.language, Description: b.description, CreatedBy: &p.UserID}); err != nil {
			return err
		}
		var branchID *uuid.UUID
		if in.Copies != nil {
			_, br, err := s.addCopies(ctx, q, tx, p, id, *in.Copies)
			if err != nil {
				return err
			}
			branchID = &br
		}
		if out, err = s.book(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "book", "library.book.create", id, branchID, nil, out, m)
	})
	return out, err
}

// UpdateBook edits a title's details (copies are edited one by one).
func (s *Service) UpdateBook(ctx context.Context, p *auth.Principal, id uuid.UUID, in bookRequest, m audit.Meta) (Book, error) {
	b, err := parseBook(in)
	if err != nil {
		return Book{}, err
	}
	var out Book
	err = s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := s.book(ctx, q, p, id)
		if err != nil {
			return err
		}
		if err := s.isbnFree(ctx, q, p.TenantID, b.isbn, &id); err != nil {
			return err
		}
		if err := q.LbUpdateBook(ctx, sqlc.LbUpdateBookParams{TenantID: p.TenantID, ID: id, Isbn: b.isbn, Title: b.title,
			Subtitle: b.subtitle, Authors: b.authors, Publisher: b.publisher, Edition: b.edition, PublishYear: b.year,
			Category: b.category, Language: b.language, Description: b.description}); err != nil {
			return err
		}
		if out, err = s.book(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "book", "library.book.update", id, nil, before.BookSummary, out.BookSummary, m)
	})
	return out, err
}

// DeleteBook removes a title from the catalog and withdraws its copies, unless a copy is issued.
func (s *Service) DeleteBook(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		if _, err := q.LbBook(ctx, sqlc.LbBookParams{TenantID: p.TenantID, ID: id}); database.IsNoRows(err) {
			return errBook
		} else if err != nil {
			return err
		}
		all, err := q.LbCopies(ctx, sqlc.LbCopiesParams{TenantID: p.TenantID, BookID: id})
		if err != nil {
			return err
		}
		for _, c := range all {
			if c.Status == CopyIssued {
				return errCopiesIssued
			}
			if !p.CanAccessBranch(c.BranchID) && c.Status != CopyWithdrawn {
				return errCopiesElsewhere
			}
		}
		if err := q.LbWithdrawCopies(ctx, sqlc.LbWithdrawCopiesParams{TenantID: p.TenantID, BookID: id}); err != nil {
			return err
		}
		if err := q.LbDeleteBook(ctx, sqlc.LbDeleteBookParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "book", "library.book.delete", id, nil, map[string]any{"copies": len(all)}, nil, m)
	})
}

// AddCopies adds copies of a title to a branch.
func (s *Service) AddCopies(ctx context.Context, p *auth.Principal, bookID uuid.UUID, in copiesRequest, m audit.Meta) (Book, error) {
	var out Book
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		if _, err := q.LbBook(ctx, sqlc.LbBookParams{TenantID: p.TenantID, ID: bookID}); database.IsNoRows(err) {
			return errBook
		} else if err != nil {
			return err
		}
		ids, branchID, err := s.addCopies(ctx, q, tx, p, bookID, in)
		if err != nil {
			return err
		}
		if out, err = s.book(ctx, q, p, bookID); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "book", "library.copy.create", bookID, &branchID, nil, map[string]any{"copies": ids}, m)
	})
	return out, err
}

func (s *Service) loadCopy(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (sqlc.LbCopyRow, error) {
	c, err := q.LbCopy(ctx, sqlc.LbCopyParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) || err == nil && !p.CanAccessBranch(c.BranchID) {
		return c, errCopy
	}
	return c, err
}

// UpdateCopy edits a copy: barcode, rack, price, acquisition and its status (not into or out of "issued", which
// circulation owns).
func (s *Service) UpdateCopy(ctx context.Context, p *auth.Principal, id uuid.UUID, in copyRequest, m audit.Meta) (Copy, error) {
	acquired, err := pgDate(in.AcquiredOn)
	if err != nil {
		return Copy{}, fieldErr("acquired_on", "date", "Must be a date (YYYY-MM-DD).")
	}
	barcode := trimPtr(in.Barcode)
	var out Copy
	err = s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		c, err := s.loadCopy(ctx, q, p, id)
		if err != nil {
			return err
		}
		// issued and on_hold belong to circulation (D060): a copy can't be edited into or out of them.
		desk := func(st string) bool { return st == CopyIssued || st == CopyOnHold }
		if desk(c.Status) || desk(in.Status) {
			if c.Status != in.Status {
				if desk(c.Status) {
					return errCopyIssued
				}
				return fieldErr("status", "issued", "Copies are issued from the circulation desk.")
			}
		}
		if barcode != nil {
			taken, err := q.LbBarcodeTaken(ctx, sqlc.LbBarcodeTakenParams{TenantID: p.TenantID, Barcode: barcode, ExceptID: &id})
			if err != nil {
				return err
			}
			if taken {
				return errBarcode
			}
		}
		if err := q.LbUpdateCopy(ctx, sqlc.LbUpdateCopyParams{TenantID: p.TenantID, ID: id, Barcode: barcode,
			Rack: trimPtr(in.Rack), PriceMinor: in.PriceMinor, AcquiredOn: acquired, Source: in.Source,
			Notes: trimPtr(in.Notes), Status: in.Status}); err != nil {
			return err
		}
		r, err := s.loadCopy(ctx, q, p, id)
		if err != nil {
			return err
		}
		out = copyOf(sqlc.LbCopiesRow(r))
		return s.audit(ctx, tx, p, "book_copy", "library.copy.update", id, &c.BranchID, copyOf(sqlc.LbCopiesRow(c)), out, m)
	})
	return out, err
}

// Lookup finds a copy by accession number or barcode in the caller's branches.
func (s *Service) Lookup(ctx context.Context, p *auth.Principal, code string) (CopyWithBook, error) {
	code = strings.TrimSpace(code)
	var out CopyWithBook
	if code == "" {
		return out, errCopy
	}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		c, err := q.LbCopyByCode(ctx, sqlc.LbCopyByCodeParams{TenantID: p.TenantID, Code: code})
		if database.IsNoRows(err) || err == nil && !p.CanAccessBranch(c.BranchID) {
			return errCopy
		}
		if err != nil {
			return err
		}
		b, err := q.LbBook(ctx, sqlc.LbBookParams{TenantID: p.TenantID, ID: c.BookID})
		if err != nil {
			return err
		}
		out = CopyWithBook{Copy: copyOf(sqlc.LbCopiesRow(c)), Title: b.Title, Authors: b.Authors}
		return nil
	})
	return out, err
}
