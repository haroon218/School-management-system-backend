package admissions

import (
	"context"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Files hands an applicant's uploaded documents over to the new student on enrolment (files module, wired in
// internal/app). It moves ready files of one owner type to another inside tx and returns how many moved.
// It also takes uploads from the online form, where nobody is signed in (D046).
type Files interface {
	Retag(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, ids []uuid.UUID, from, to string, ownerID uuid.UUID) (int64, error)
	// PublicUpload registers a pending application_document file with no uploader and signs its PUT URL.
	PublicUpload(ctx context.Context, tenantID uuid.UUID, fileName, mime string, size int64, m audit.Meta) (PublicUpload, error)
	// CompletePublic checks a public upload reached storage and marks it ready, inside tx.
	CompletePublic(ctx context.Context, tx pgx.Tx, tenantID, fileID uuid.UUID) error
}

// PublicUpload is where the online form PUTs a document before submitting.
type PublicUpload struct {
	FileID    uuid.UUID         `json:"file_id"`
	FileName  string            `json:"file_name"`
	Method    string            `json:"method"`
	URL       string            `json:"url"`
	Headers   map[string]string `json:"headers,omitempty"`
	ExpiresAt time.Time         `json:"expires_at"`
}

type publicUploadRequest struct {
	FileName  string `json:"file_name" validate:"required,max=255"`
	Mime      string `json:"mime" validate:"required,max=100"`
	SizeBytes int64  `json:"size_bytes" validate:"required,min=1"`
}

var errNoUploads = apperr.Unavailable("storage_unavailable", "Document uploads aren't available; bring the documents to the school.")

// PublicUploadDocument starts a document upload for the online form while it is open.
func (s *Service) PublicUploadDocument(ctx context.Context, slug, code string, in publicUploadRequest, m audit.Meta) (PublicUpload, error) {
	if s.files == nil {
		return PublicUpload{}, errNoUploads
	}
	var tenantID uuid.UUID
	err := s.public(ctx, slug, code, func(_ context.Context, _ pgx.Tx, _ *sqlc.Queries, p *auth.Principal, f PublicForm, _ sqlc.AdmBranchRow, _ sqlc.AdmissionFormConfig) error {
		if !f.Open {
			return errFormClosed
		}
		tenantID = p.TenantID
		return nil
	})
	if err != nil {
		return PublicUpload{}, err
	}
	return s.files.PublicUpload(ctx, tenantID, in.FileName, in.Mime, in.SizeBytes, m)
}

// attachAll attaches documents sent with a new application; online ones are public uploads completed here.
func (s *Service) attachAll(ctx context.Context, tx pgx.Tx, q *sqlc.Queries, p *auth.Principal, appID uuid.UUID, online bool, docs []parsedDoc) error {
	for _, d := range docs {
		if online {
			if s.files == nil {
				return errNoUploads
			}
			if err := s.files.CompletePublic(ctx, tx, p.TenantID, d.fileID); err != nil {
				if e := apperr.As(err); e != nil && (e.Kind == apperr.KindNotFound || e.Code == "upload_missing" || e.Code == "upload_mismatch") {
					return fieldErr("documents", "not_ready", "A document didn't finish uploading; upload it again.")
				}
				return err
			}
		}
		if _, err := attach(ctx, q, p.TenantID, appID, d.typ, d.fileID, userPtr(p)); err != nil {
			return err
		}
	}
	return nil
}

type parsedDoc struct {
	typ    string
	fileID uuid.UUID
}

func parseDocs(in []documentRequest) ([]parsedDoc, error) {
	out := make([]parsedDoc, len(in))
	for i, d := range in {
		id, err := d.check()
		if err != nil {
			return nil, err
		}
		out[i] = parsedDoc{d.Type, id}
	}
	return out, nil
}

// documentTypes matches the Students module's list so documents carry over unchanged (D045).
var documentTypes = []string{
	"birth_certificate", "national_id", "photo", "previous_school_record", "leaving_certificate", "medical", "other",
}

const maxDocuments = 20

type documentRequest struct {
	Type   string `json:"type" validate:"required"`
	FileID string `json:"file_id" validate:"required,uuid"`
}

// Document is a file attached to an application.
type Document struct {
	ID        uuid.UUID `json:"id"`
	Type      string    `json:"type"`
	FileID    uuid.UUID `json:"file_id"`
	FileName  string    `json:"file_name"`
	Mime      string    `json:"mime"`
	SizeBytes int64     `json:"size_bytes"`
	CreatedAt time.Time `json:"created_at"`
}

var (
	errDocument     = apperr.NotFound("Document")
	errDocumentFile = fieldErr("file_id", "not_ready", "Upload the file first (purpose application_document); a file can be attached once.")
	errTooManyDocs  = apperr.Rule("too_many_documents", "An application can have at most 20 documents.")
)

func (r documentRequest) check() (uuid.UUID, error) {
	if !slices.Contains(documentTypes, r.Type) {
		return uuid.Nil, fieldErr("type", "oneof", "Unknown document type.")
	}
	id, err := uuid.Parse(r.FileID)
	if err != nil {
		return uuid.Nil, fieldErr("file_id", "uuid", "Must be a UUID.")
	}
	return id, nil
}

// attach links a ready, unused application_document file to the application. createdBy is nil for the online form.
func attach(ctx context.Context, q *sqlc.Queries, tenantID, appID uuid.UUID, typ string, fileID uuid.UUID, createdBy *uuid.UUID) (uuid.UUID, error) {
	ok, err := q.AdmDocumentFileOK(ctx, sqlc.AdmDocumentFileOKParams{TenantID: tenantID, FileID: fileID})
	if err != nil {
		return uuid.Nil, err
	}
	if !ok {
		return uuid.Nil, errDocumentFile
	}
	id := newID()
	return id, q.AdmInsertDocument(ctx, sqlc.AdmInsertDocumentParams{ID: id, TenantID: tenantID, ApplicationID: appID,
		Type: typ, FileID: fileID, CreatedBy: createdBy})
}

func documents(ctx context.Context, q *sqlc.Queries, tenantID, appID uuid.UUID) ([]Document, error) {
	rows, err := q.AdmListDocuments(ctx, sqlc.AdmListDocumentsParams{TenantID: tenantID, ApplicationID: appID})
	if err != nil {
		return nil, err
	}
	out := make([]Document, 0, len(rows))
	for _, r := range rows {
		out = append(out, Document{ID: r.ID, Type: r.Type, FileID: r.FileID, FileName: r.FileName, Mime: r.Mime,
			SizeBytes: r.SizeBytes, CreatedAt: r.CreatedAt})
	}
	return out, nil
}

// ListDocuments returns an application's documents, oldest first.
func (s *Service) ListDocuments(ctx context.Context, p *auth.Principal, appID uuid.UUID) ([]Document, error) {
	var out []Document
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		if _, err := s.getApplication(ctx, q, p, appID); err != nil {
			return err
		}
		var err error
		out, err = documents(ctx, q, p.TenantID, appID)
		return err
	})
	return out, err
}

// AddDocument attaches an uploaded file to an open application.
func (s *Service) AddDocument(ctx context.Context, p *auth.Principal, appID uuid.UUID, in documentRequest, m audit.Meta) (Document, error) {
	fileID, err := in.check()
	if err != nil {
		return Document{}, err
	}
	var out Document
	err = s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		a, err := s.lock(ctx, q, p, appID)
		if err != nil {
			return err
		}
		if !slices.Contains(openStatuses, a.Status) {
			return errNotOpen
		}
		if n, err := q.AdmCountDocuments(ctx, sqlc.AdmCountDocumentsParams{TenantID: p.TenantID, ApplicationID: appID}); err != nil {
			return err
		} else if n >= maxDocuments {
			return errTooManyDocs
		}
		id, err := attach(ctx, q, p.TenantID, appID, in.Type, fileID, userPtr(p))
		if err != nil {
			return err
		}
		list, err := documents(ctx, q, p.TenantID, appID)
		if err != nil {
			return err
		}
		for _, d := range list {
			if d.ID == id {
				out = d
			}
		}
		return s.audit(ctx, tx, p, "admissions.document.add", "application_document", id, a.BranchID, nil, out, m)
	})
	return out, err
}

// RemoveDocument detaches a document from an open application; the file can then be deleted through /files.
func (s *Service) RemoveDocument(ctx context.Context, p *auth.Principal, appID, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		a, err := s.lock(ctx, q, p, appID)
		if err != nil {
			return err
		}
		if !slices.Contains(openStatuses, a.Status) {
			return errNotOpen
		}
		n, err := q.AdmDeleteDocument(ctx, sqlc.AdmDeleteDocumentParams{TenantID: p.TenantID, ApplicationID: appID, ID: id})
		if err != nil {
			return err
		}
		if n == 0 {
			return errDocument
		}
		return s.audit(ctx, tx, p, "admissions.document.remove", "application_document", id, a.BranchID, nil, nil, m)
	})
}

// handOver retags the application's files as student documents and returns them for the admission body.
func (s *Service) handOver(ctx context.Context, tx pgx.Tx, q *sqlc.Queries, tenantID, appID uuid.UUID) ([]map[string]string, error) {
	list, err := documents(ctx, q, tenantID, appID)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	if s.files == nil {
		return nil, nil
	}
	ids := make([]uuid.UUID, len(list))
	for i, d := range list {
		ids[i] = d.FileID
	}
	if _, err := s.files.Retag(ctx, tx, tenantID, ids, "application_document", "student_document", appID); err != nil {
		return nil, err
	}
	out := make([]map[string]string, len(list))
	for i, d := range list {
		out[i] = map[string]string{"type": d.Type, "file_id": d.FileID.String()}
	}
	return out, nil
}
