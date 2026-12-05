package students

import (
	"context"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// DocumentTypes is the closed list of what a student (or applicant) document can be (D045).
var DocumentTypes = []string{
	"birth_certificate", "national_id", "photo", "previous_school_record", "leaving_certificate", "medical", "other",
}

// documentRequest attaches an uploaded file (owner type student_document, completed) to a student.
type documentRequest struct {
	Type   string `json:"type" validate:"required"`
	FileID string `json:"file_id" validate:"required,uuid"`
}

// Document is one of a student's documents.
type Document struct {
	ID             uuid.UUID  `json:"id"`
	Type           string     `json:"type"`
	FileID         uuid.UUID  `json:"file_id"`
	FileName       string     `json:"file_name"`
	Mime           string     `json:"mime"`
	SizeBytes      int64      `json:"size_bytes"`
	VerifiedBy     *uuid.UUID `json:"verified_by"`
	VerifiedByName string     `json:"verified_by_name,omitempty"`
	VerifiedAt     *time.Time `json:"verified_at"`
	CreatedAt      time.Time  `json:"created_at"`
}

var (
	errDocumentFound = apperr.NotFound("Document")
	errDocumentFile  = fieldErr("file_id", "not_ready", "Upload the file first (purpose student_document); a file can be attached once.")
)

func checkDocument(typ, fileID string) (uuid.UUID, error) {
	if !slices.Contains(DocumentTypes, typ) {
		return uuid.Nil, fieldErr("type", "oneof", "Unknown document type.")
	}
	id, err := uuid.Parse(fileID)
	if err != nil {
		return uuid.Nil, fieldErr("file_id", "uuid", "Must be a UUID.")
	}
	return id, nil
}

// attachDocument links a ready, unused student_document file to the student (no access checks).
func attachDocument(ctx context.Context, q *sqlc.Queries, p *auth.Principal, studentID uuid.UUID, typ string, fileID uuid.UUID) (uuid.UUID, error) {
	ok, err := q.StudentDocumentFile(ctx, sqlc.StudentDocumentFileParams{TenantID: p.TenantID, FileID: fileID})
	if err != nil {
		return uuid.Nil, err
	}
	if !ok {
		return uuid.Nil, errDocumentFile
	}
	id := uuid.Must(uuid.NewV7())
	return id, q.InsertStudentDocument(ctx, sqlc.InsertStudentDocumentParams{ID: id, TenantID: p.TenantID, StudentID: studentID,
		Type: typ, FileID: fileID, CreatedBy: &p.UserID})
}

func listDocuments(ctx context.Context, q *sqlc.Queries, tenantID, studentID uuid.UUID) ([]Document, error) {
	rows, err := q.ListStudentDocuments(ctx, sqlc.ListStudentDocumentsParams{TenantID: tenantID, StudentID: studentID})
	if err != nil {
		return nil, err
	}
	out := make([]Document, 0, len(rows))
	for _, r := range rows {
		out = append(out, Document{ID: r.ID, Type: r.Type, FileID: r.FileID, FileName: r.FileName, Mime: r.Mime,
			SizeBytes: r.SizeBytes, VerifiedBy: r.VerifiedBy, VerifiedByName: r.VerifiedByName, VerifiedAt: r.VerifiedAt,
			CreatedAt: r.CreatedAt})
	}
	return out, nil
}

func documentOf(list []Document, id uuid.UUID) Document {
	for _, d := range list {
		if d.ID == id {
			return d
		}
	}
	return Document{}
}

// ListDocuments returns a student's documents, oldest first.
func (s *Service) ListDocuments(ctx context.Context, p *auth.Principal, studentID uuid.UUID) ([]Document, error) {
	var out []Document
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		if _, err := loadProfile(ctx, q, p, studentID); err != nil {
			return err
		}
		var err error
		out, err = listDocuments(ctx, q, p.TenantID, studentID)
		return err
	})
	return out, err
}

// AddDocument attaches an uploaded file to the student.
func (s *Service) AddDocument(ctx context.Context, p *auth.Principal, studentID uuid.UUID, in documentRequest, m audit.Meta) (Document, error) {
	fileID, err := checkDocument(in.Type, in.FileID)
	if err != nil {
		return Document{}, err
	}
	var out Document
	err = database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		st, err := loadProfile(ctx, q, p, studentID)
		if err != nil {
			return err
		}
		id, err := attachDocument(ctx, q, p, studentID, in.Type, fileID)
		if err != nil {
			return err
		}
		list, err := listDocuments(ctx, q, p.TenantID, studentID)
		if err != nil {
			return err
		}
		out = documentOf(list, id)
		return s.audit(ctx, tx, p, "students.document.add", "student_document", id, &st.BranchID, nil, out, m)
	})
	return out, err
}

// documentChange loads a student's document for verify/remove.
func (s *Service) documentChange(ctx context.Context, p *auth.Principal, studentID, id uuid.UUID,
	fn func(context.Context, pgx.Tx, *sqlc.Queries, sqlc.GetStudentRow, sqlc.StudentDocument) error) error {
	return database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		st, err := loadProfile(ctx, q, p, studentID)
		if err != nil {
			return err
		}
		d, err := q.GetStudentDocument(ctx, sqlc.GetStudentDocumentParams{TenantID: p.TenantID, StudentID: studentID, ID: id})
		if database.IsNoRows(err) {
			return errDocumentFound
		} else if err != nil {
			return err
		}
		return fn(ctx, tx, q, st, d)
	})
}

// VerifyDocument records that someone checked the original (idempotent: the first verification stands).
func (s *Service) VerifyDocument(ctx context.Context, p *auth.Principal, studentID, id uuid.UUID, m audit.Meta) (Document, error) {
	var out Document
	err := s.documentChange(ctx, p, studentID, id, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries, st sqlc.GetStudentRow, d sqlc.StudentDocument) error {
		if d.VerifiedAt == nil {
			now := s.clock.Now()
			if err := q.VerifyStudentDocument(ctx, sqlc.VerifyStudentDocumentParams{VerifiedBy: &p.UserID, VerifiedAt: &now,
				TenantID: p.TenantID, ID: id}); err != nil {
				return err
			}
			if err := s.audit(ctx, tx, p, "students.document.verify", "student_document", id, &st.BranchID, nil,
				map[string]any{"type": d.Type, "file_id": d.FileID}, m); err != nil {
				return err
			}
		}
		list, err := listDocuments(ctx, q, p.TenantID, studentID)
		out = documentOf(list, id)
		return err
	})
	return out, err
}

// RemoveDocument detaches a document; the file itself can then be deleted through /files.
func (s *Service) RemoveDocument(ctx context.Context, p *auth.Principal, studentID, id uuid.UUID, m audit.Meta) error {
	return s.documentChange(ctx, p, studentID, id, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries, st sqlc.GetStudentRow, d sqlc.StudentDocument) error {
		if err := q.DeleteStudentDocument(ctx, sqlc.DeleteStudentDocumentParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "students.document.remove", "student_document", id, &st.BranchID,
			map[string]any{"type": d.Type, "file_id": d.FileID}, nil, m)
	})
}
