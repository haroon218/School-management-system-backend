package files

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/clock"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/core/storage"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

const (
	uploadTTL   = 15 * time.Minute
	downloadTTL = 5 * time.Minute
)

// Service manages file metadata and signs storage URLs.
type Service struct {
	db    *pgxpool.Pool
	clock clock.Clock
	store storage.Storage
}

type uploadRequest struct {
	OwnerType string  `json:"owner_type" validate:"required"`
	OwnerID   *string `json:"owner_id" validate:"omitempty,uuid"`
	FileName  string  `json:"file_name" validate:"required,max=255"`
	Mime      string  `json:"mime" validate:"required,max=100"`
	SizeBytes int64   `json:"size_bytes" validate:"required,min=1"`
}

// File is a stored file's metadata.
type File struct {
	ID         uuid.UUID  `json:"id"`
	OwnerType  string     `json:"owner_type"`
	OwnerID    *uuid.UUID `json:"owner_id"`
	FileName   string     `json:"file_name"`
	Mime       string     `json:"mime"`
	SizeBytes  int64      `json:"size_bytes"`
	Status     string     `json:"status"` // pending | ready
	UploadedBy uuid.UUID  `json:"uploaded_by"`
	CreatedAt  time.Time  `json:"created_at"`
}

// SignedURL is a pre-signed request the client makes directly to storage.
type SignedURL struct {
	Method    string            `json:"method"`
	URL       string            `json:"url"`
	Headers   map[string]string `json:"headers,omitempty"`
	ExpiresAt time.Time         `json:"expires_at"`
}

// Upload is a new pending file and where to PUT its bytes.
type Upload struct {
	File   File      `json:"file"`
	Upload SignedURL `json:"upload"`
}

// Download is a ready file and a short-lived link to it.
type Download struct {
	File     File      `json:"file"`
	Download SignedURL `json:"download"`
}

var (
	errFileFound   = apperr.NotFound("File")
	errUnavailable = apperr.Unavailable("storage_unavailable", "File storage is not configured on this server.")
	errMissing     = apperr.Rule("upload_missing", "The file hasn't been uploaded yet; upload it, then try again.")
	errMismatch    = apperr.Rule("upload_mismatch", "The uploaded file's size doesn't match; upload it again.")
	errNotReady    = apperr.Rule("upload_pending", "The upload hasn't been completed yet.")
	errInUse       = apperr.Conflict("file_in_use", "This file is attached to a record; remove it there.")
)

func fieldErr(field, code, msg string) error {
	return apperr.Validation([]apperr.FieldError{{Field: field, Code: code, Message: msg}})
}

func storageErr(err error) error {
	if errors.Is(err, storage.ErrDisabled) {
		return errUnavailable
	}
	return fmt.Errorf("storage: %w", err)
}

func (s *Service) tx(ctx context.Context, p *auth.Principal, fn func(context.Context, pgx.Tx, *sqlc.Queries) error) error {
	return database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		return fn(ctx, tx, sqlc.New(tx))
	})
}

func fileOut(r sqlc.GetFileRow) File {
	return File{ID: r.ID, OwnerType: r.OwnerType, OwnerID: r.OwnerID, FileName: r.FileName, Mime: r.Mime, SizeBytes: r.SizeBytes,
		Status: r.Status, UploadedBy: r.UploadedBy, CreatedAt: r.CreatedAt}
}

// CreateUpload registers a pending file and signs a PUT URL for it. Objects live under a per-tenant prefix.
func (s *Service) CreateUpload(ctx context.Context, p *auth.Principal, in uploadRequest, m audit.Meta) (Upload, error) {
	ot, ok := ownerTypes[in.OwnerType]
	if !ok {
		return Upload{}, fieldErr("owner_type", "oneof", "Unknown file purpose.")
	}
	if !p.Can(ot.upload) {
		return Upload{}, apperr.Forbidden()
	}
	if !slices.Contains(ot.mimes, in.Mime) {
		return Upload{}, fieldErr("mime", "file_type", "This file type isn't allowed here.")
	}
	if in.SizeBytes > ot.maxBytes {
		return Upload{}, fieldErr("size_bytes", "max", fmt.Sprintf("The file is too large (max %d MB).", ot.maxBytes/mb))
	}
	id := uuid.Must(uuid.NewV7())
	now := s.clock.Now().UTC()
	name := safeName(in.FileName)
	key := fmt.Sprintf("tenants/%s/%s/%s/%s/%s", p.TenantID, in.OwnerType, now.Format("2006/01"), id, name)
	url, headers, err := s.store.PresignPut(ctx, key, in.Mime, uploadTTL)
	if err != nil {
		return Upload{}, storageErr(err)
	}
	var ownerID *uuid.UUID
	if in.OwnerID != nil {
		o := uuid.MustParse(*in.OwnerID)
		ownerID = &o
	}
	var out Upload
	err = s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		if err := q.InsertFile(ctx, sqlc.InsertFileParams{
			ID: id, TenantID: p.TenantID, OwnerType: in.OwnerType, OwnerID: ownerID, BucketKey: key, FileName: name,
			Mime: in.Mime, SizeBytes: in.SizeBytes, UploadedBy: p.UserID,
		}); err != nil {
			return err
		}
		r, err := q.GetFile(ctx, sqlc.GetFileParams{TenantID: p.TenantID, ID: id})
		if err != nil {
			return err
		}
		out = Upload{File: fileOut(r), Upload: SignedURL{Method: "PUT", URL: url, Headers: headers, ExpiresAt: now.Add(uploadTTL)}}
		return audit.Write(ctx, tx, audit.Entry{TenantID: p.TenantID, ActorID: &p.UserID, Action: "system.file.upload",
			EntityType: "file", EntityID: &id, After: out.File}, m)
	})
	return out, err
}

func (s *Service) load(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID, need func(ownerType) bool) (sqlc.GetFileRow, error) {
	r, err := q.GetFile(ctx, sqlc.GetFileParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) {
		return r, errFileFound
	}
	if err != nil {
		return r, err
	}
	if ot, ok := ownerTypes[r.OwnerType]; !ok || !need(ot) {
		return r, errFileFound // don't reveal files the caller can't see
	}
	return r, nil
}

// Complete checks the object reached storage with the declared size and marks the file ready.
func (s *Service) Complete(ctx context.Context, p *auth.Principal, id uuid.UUID, _ audit.Meta) (File, error) {
	var out File
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		r, err := s.load(ctx, q, p, id, func(ot ownerType) bool { return p.Can(ot.upload) })
		if err != nil {
			return err
		}
		if r.Status == "ready" {
			out = fileOut(r)
			return nil
		}
		if r.UploadedBy != p.UserID {
			return errFileFound
		}
		size, err := s.store.Stat(ctx, r.BucketKey)
		switch {
		case errors.Is(err, storage.ErrNotFound):
			return errMissing
		case err != nil:
			return storageErr(err)
		case size != r.SizeBytes:
			_ = s.store.Delete(ctx, r.BucketKey)
			return errMismatch
		}
		if _, err := q.MarkFileReady(ctx, sqlc.MarkFileReadyParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		r.Status = "ready"
		out = fileOut(r)
		return nil
	})
	return out, err
}

// Get returns a ready file with a short-lived download link.
func (s *Service) Get(ctx context.Context, p *auth.Principal, id uuid.UUID, _ audit.Meta) (Download, error) {
	var r sqlc.GetFileRow
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		var err error
		r, err = s.load(ctx, q, p, id, func(ot ownerType) bool { return p.Can(ot.view) || p.Can(ot.upload) })
		return err
	})
	if err != nil {
		return Download{}, err
	}
	if r.Status != "ready" {
		return Download{}, errNotReady
	}
	url, err := s.store.PresignGet(ctx, r.BucketKey, r.FileName, downloadTTL)
	if err != nil {
		return Download{}, storageErr(err)
	}
	return Download{File: fileOut(r), Download: SignedURL{Method: "GET", URL: url, ExpiresAt: s.clock.Now().UTC().Add(downloadTTL)}}, nil
}

// Delete soft-deletes a file that no record uses. The object is kept (retention); a cleanup job can purge it.
func (s *Service) Delete(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) (struct{}, error) {
	return struct{}{}, s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		r, err := s.load(ctx, q, p, id, func(ot ownerType) bool { return p.Can(ot.upload) })
		if err != nil {
			return err
		}
		used, err := q.FileReferenced(ctx, sqlc.FileReferencedParams{TenantID: p.TenantID, ID: id})
		if err != nil {
			return err
		}
		if used {
			return errInUse
		}
		if _, err := q.SoftDeleteFile(ctx, sqlc.SoftDeleteFileParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{TenantID: p.TenantID, ActorID: &p.UserID, Action: "system.file.delete",
			EntityType: "file", EntityID: &id, Before: fileOut(r)}, m)
	})
}

// Retag hands ready files of one owner type over to another owner inside the caller's transaction (an
// applicant's documents become the new student's, D045). It returns how many files moved.
func (s *Service) Retag(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, ids []uuid.UUID, from, to string, ownerID uuid.UUID) (int64, error) {
	if _, ok := ownerTypes[to]; !ok {
		return 0, fmt.Errorf("files: unknown owner type %q", to)
	}
	return sqlc.New(tx).RetagFiles(ctx, sqlc.RetagFilesParams{ToType: to, OwnerID: &ownerID, TenantID: tenantID, Ids: ids, FromType: from})
}
