package hr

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

// Staff records (3.2, D048): contract history, typed documents and exits.

const permEmployeeManage = "hr.employee.manage"

// EmployeeDocumentTypes is the closed list of what an employee document can be.
var EmployeeDocumentTypes = []string{
	"national_id", "cv", "degree", "experience_letter", "appointment_letter", "contract", "medical",
	"police_verification", "photo", "other",
}

var exitKinds = []string{"resignation", "termination", "retirement", "contract_end", "death", "other"}

var (
	errContract        = apperr.NotFound("Contract")
	errEmpDocument     = apperr.NotFound("Document")
	errExit            = apperr.NotFound("Exit")
	errContractOverlap = apperr.Conflict("contract_overlap", "This contract overlaps another contract of the same person.")
	errAlreadyExited   = apperr.Conflict("already_exited", "An exit is already recorded for this person.")
	errExitSettled     = apperr.Conflict("exit_settled", "The final settlement is done; the exit can't be undone.")
	errExitRecorded    = apperr.Conflict("exit_recorded", "This person has a recorded exit; undo the exit instead.")
	errEmpDocFile      = fieldErr("file_id", "not_ready", "Upload the file first (purpose employee_document); a file can be attached once.")
)

// Contract is one entry of an employee's contract history. salary_minor is only shown to hr.employee.manage.
type Contract struct {
	ID          uuid.UUID  `json:"id"`
	Type        string     `json:"type"`
	StartDate   Date       `json:"start_date"`
	EndDate     Date       `json:"end_date"`
	SalaryMinor *int64     `json:"salary_minor"`
	Terms       *string    `json:"terms"`
	FileID      *uuid.UUID `json:"file_id"`
	FileName    string     `json:"file_name,omitempty"`
	IsCurrent   bool       `json:"is_current"`
	CreatedAt   time.Time  `json:"created_at"`
}

type contractRequest struct {
	Type        string  `json:"type" validate:"required,oneof=permanent contract visiting probation"`
	StartDate   string  `json:"start_date" validate:"required,datetime=2006-01-02"`
	EndDate     *string `json:"end_date" validate:"omitempty,datetime=2006-01-02"`
	SalaryMinor *int64  `json:"salary_minor" validate:"omitempty,min=0"`
	Terms       *string `json:"terms" validate:"omitempty,max=4000"`
	FileID      *string `json:"file_id" validate:"omitempty,uuid"`
}

// EmployeeDocument is one of an employee's documents.
type EmployeeDocument struct {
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

type employeeDocumentRequest struct {
	Type   string `json:"type" validate:"required"`
	FileID string `json:"file_id" validate:"required,uuid"`
}

// Exit is a recorded departure with its final-settlement state.
type Exit struct {
	Kind             string     `json:"kind"`
	NoticeDate       Date       `json:"notice_date"`
	LastWorkingDay   Date       `json:"last_working_day"`
	Reason           *string    `json:"reason"`
	SettlementStatus string     `json:"settlement_status"`
	SettlementNote   *string    `json:"settlement_note"`
	SettledByName    string     `json:"settled_by_name,omitempty"`
	SettledAt        *time.Time `json:"settled_at"`
	RecordedByName   string     `json:"recorded_by_name,omitempty"`
	CreatedAt        time.Time  `json:"created_at"`
	// LeaveCancelled counts leave requests after the last working day that the exit cancelled (POST only).
	LeaveCancelled int `json:"leave_cancelled,omitempty"`
}

type exitRequest struct {
	Kind           string  `json:"kind" validate:"required,oneof=resignation termination retirement contract_end death other"`
	NoticeDate     *string `json:"notice_date" validate:"omitempty,datetime=2006-01-02"`
	LastWorkingDay string  `json:"last_working_day" validate:"required,datetime=2006-01-02"`
	Reason         *string `json:"reason" validate:"omitempty,max=2000"`
}

type settlementRequest struct {
	Status string  `json:"status" validate:"required,oneof=pending settled waived"`
	Note   *string `json:"note" validate:"omitempty,max=1000"`
}

func (s *Service) recordAudit(ctx context.Context, tx pgx.Tx, p *auth.Principal, action, entity string, id uuid.UUID,
	branchID uuid.UUID, before, after any, m audit.Meta) error {
	return s.leaveAudit(ctx, tx, p, action, entity, id, &branchID, before, after, m)
}

func mustDate(field, v string) (time.Time, error) {
	t, err := time.Parse(time.DateOnly, v)
	if err != nil {
		return time.Time{}, fieldErr(field, "date", "Must be a date (YYYY-MM-DD).")
	}
	return t, nil
}

// ── Contracts ──

func (s *Service) contracts(ctx context.Context, q *sqlc.Queries, p *auth.Principal, employeeID uuid.UUID) ([]Contract, error) {
	rows, err := q.HrListContracts(ctx, sqlc.HrListContractsParams{TenantID: p.TenantID, EmployeeID: employeeID})
	if err != nil {
		return nil, err
	}
	today := s.localToday(ctx, q, p.TenantID)
	showPay := p.Can(permEmployeeManage)
	out := make([]Contract, 0, len(rows))
	for _, r := range rows {
		c := Contract{ID: r.ID, Type: r.Type, StartDate: fromPG(r.StartDate), EndDate: fromPG(r.EndDate), Terms: r.Terms,
			FileID: r.FileID, FileName: r.FileName, CreatedAt: r.CreatedAt}
		if showPay {
			c.SalaryMinor = r.SalaryMinor
		}
		c.IsCurrent = !c.StartDate.After(today) && (c.EndDate.IsZero() || !c.EndDate.Before(today))
		out = append(out, c)
	}
	return out, nil
}

func contractOf(list []Contract, id uuid.UUID) Contract {
	for _, c := range list {
		if c.ID == id {
			return c
		}
	}
	return Contract{}
}

// syncEmploymentType copies today's contract type onto the employee.
func (s *Service) syncEmploymentType(ctx context.Context, q *sqlc.Queries, p *auth.Principal, e EmployeeResponse) error {
	today := s.localToday(ctx, q, p.TenantID)
	typ, err := q.HrCurrentContractType(ctx, sqlc.HrCurrentContractTypeParams{TenantID: p.TenantID, EmployeeID: e.ID,
		OnDate: pgDate(&today)})
	if database.IsNoRows(err) || (err == nil && typ == e.EmploymentType) {
		return nil
	} else if err != nil {
		return err
	}
	return q.HrSetEmploymentType(ctx, sqlc.HrSetEmploymentTypeParams{EmploymentType: typ, UpdatedBy: &p.UserID,
		TenantID: p.TenantID, ID: e.ID})
}

// ListContracts returns an employee's contracts, newest first.
func (s *Service) ListContracts(ctx context.Context, p *auth.Principal, employeeID uuid.UUID) ([]Contract, error) {
	var out []Contract
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		if _, err := load(ctx, q, p, employeeID); err != nil {
			return err
		}
		var err error
		out, err = s.contracts(ctx, q, p, employeeID)
		return err
	})
	return out, err
}

type contractDraft struct {
	start      time.Time
	end        *time.Time
	fileID     *uuid.UUID
	salary     *int64
	terms      *string
	typ        string
	contractID uuid.UUID
}

func (s *Service) checkContract(ctx context.Context, q *sqlc.Queries, p *auth.Principal, e EmployeeResponse, in contractRequest, id uuid.UUID) (contractDraft, error) {
	d := contractDraft{typ: in.Type, salary: in.SalaryMinor, terms: trimPtr(in.Terms), contractID: id}
	var err error
	if d.start, err = mustDate("start_date", in.StartDate); err != nil {
		return d, err
	}
	if d.end, err = optDate("end_date", in.EndDate); err != nil {
		return d, err
	}
	if d.end != nil && d.end.Before(d.start) {
		return d, fieldErr("end_date", "after", "The contract ends before it starts.")
	}
	if d.start.Before(e.JoiningDate.Time) {
		return d, fieldErr("start_date", "after", "A contract can't start before the joining date.")
	}
	if !e.ExitDate.IsZero() && d.start.After(e.ExitDate.Time) {
		return d, fieldErr("start_date", "before", "A contract can't start after the exit date.")
	}
	if d.fileID, err = optUUID("file_id", in.FileID); err != nil || d.fileID == nil {
		return d, err
	}
	ok, err := q.HrDocumentFileOK(ctx, sqlc.HrDocumentFileOKParams{TenantID: p.TenantID, FileID: *d.fileID, ExceptContract: id})
	if err != nil {
		return d, err
	}
	if !ok {
		return d, errEmpDocFile
	}
	return d, nil
}

func (s *Service) overlapCheck(ctx context.Context, q *sqlc.Queries, p *auth.Principal, employeeID uuid.UUID, d contractDraft) error {
	overlaps, err := q.HrContractOverlaps(ctx, sqlc.HrContractOverlapsParams{TenantID: p.TenantID, EmployeeID: employeeID,
		ExceptID: d.contractID, FromDate: pgDate(&d.start), ToDate: pgDate(d.end)})
	if err != nil {
		return err
	}
	if overlaps {
		return errContractOverlap
	}
	return nil
}

// AddContract records a contract. An open-ended contract that started earlier ends the day before the new one.
func (s *Service) AddContract(ctx context.Context, p *auth.Principal, employeeID uuid.UUID, in contractRequest, m audit.Meta) (Contract, error) {
	var out Contract
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		e, err := load(ctx, q, p, employeeID)
		if err != nil {
			return err
		}
		d, err := s.checkContract(ctx, q, p, e, in, uuid.Nil)
		if err != nil {
			return err
		}
		prev, err := q.HrOpenContractBefore(ctx, sqlc.HrOpenContractBeforeParams{TenantID: p.TenantID, EmployeeID: employeeID,
			Before: pgDate(&d.start)})
		if err == nil {
			end := d.start.AddDate(0, 0, -1)
			if err := q.HrEndContract(ctx, sqlc.HrEndContractParams{EndDate: pgDate(&end), TenantID: p.TenantID, ID: prev.ID}); err != nil {
				return err
			}
		} else if !database.IsNoRows(err) {
			return err
		}
		if err := s.overlapCheck(ctx, q, p, employeeID, d); err != nil {
			return err
		}
		id := uuid.Must(uuid.NewV7())
		if err := q.HrInsertContract(ctx, sqlc.HrInsertContractParams{ID: id, TenantID: p.TenantID, EmployeeID: employeeID,
			Type: d.typ, StartDate: pgDate(&d.start), EndDate: pgDate(d.end), SalaryMinor: d.salary, Terms: d.terms,
			FileID: d.fileID, CreatedBy: &p.UserID}); err != nil {
			return err
		}
		if err := s.syncEmploymentType(ctx, q, p, e); err != nil {
			return err
		}
		list, err := s.contracts(ctx, q, p, employeeID)
		if err != nil {
			return err
		}
		out = contractOf(list, id)
		return s.recordAudit(ctx, tx, p, "hr.contract.add", "employee_contract", id, e.BranchID, nil, out, m)
	})
	return out, err
}

// UpdateContract replaces a contract's fields.
func (s *Service) UpdateContract(ctx context.Context, p *auth.Principal, employeeID, id uuid.UUID, in contractRequest, m audit.Meta) (Contract, error) {
	var out Contract
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		e, err := load(ctx, q, p, employeeID)
		if err != nil {
			return err
		}
		if _, err := q.HrGetContract(ctx, sqlc.HrGetContractParams{TenantID: p.TenantID, EmployeeID: employeeID, ID: id}); database.IsNoRows(err) {
			return errContract
		} else if err != nil {
			return err
		}
		before, err := s.contracts(ctx, q, p, employeeID)
		if err != nil {
			return err
		}
		d, err := s.checkContract(ctx, q, p, e, in, id)
		if err != nil {
			return err
		}
		if err := s.overlapCheck(ctx, q, p, employeeID, d); err != nil {
			return err
		}
		if err := q.HrUpdateContract(ctx, sqlc.HrUpdateContractParams{Type: d.typ, StartDate: pgDate(&d.start),
			EndDate: pgDate(d.end), SalaryMinor: d.salary, Terms: d.terms, FileID: d.fileID, TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		if err := s.syncEmploymentType(ctx, q, p, e); err != nil {
			return err
		}
		list, err := s.contracts(ctx, q, p, employeeID)
		if err != nil {
			return err
		}
		out = contractOf(list, id)
		return s.recordAudit(ctx, tx, p, "hr.contract.update", "employee_contract", id, e.BranchID, contractOf(before, id), out, m)
	})
	return out, err
}

// DeleteContract removes a contract entered by mistake (its file stays in /files).
func (s *Service) DeleteContract(ctx context.Context, p *auth.Principal, employeeID, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		e, err := load(ctx, q, p, employeeID)
		if err != nil {
			return err
		}
		c, err := q.HrGetContract(ctx, sqlc.HrGetContractParams{TenantID: p.TenantID, EmployeeID: employeeID, ID: id})
		if database.IsNoRows(err) {
			return errContract
		} else if err != nil {
			return err
		}
		if err := q.HrDeleteContract(ctx, sqlc.HrDeleteContractParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		if err := s.syncEmploymentType(ctx, q, p, e); err != nil {
			return err
		}
		return s.recordAudit(ctx, tx, p, "hr.contract.delete", "employee_contract", id, e.BranchID,
			map[string]any{"type": c.Type, "start_date": fromPG(c.StartDate)}, nil, m)
	})
}

// ── Documents ──

func (s *Service) documents(ctx context.Context, q *sqlc.Queries, tenantID, employeeID uuid.UUID) ([]EmployeeDocument, error) {
	rows, err := q.HrListDocuments(ctx, sqlc.HrListDocumentsParams{TenantID: tenantID, EmployeeID: employeeID})
	if err != nil {
		return nil, err
	}
	out := make([]EmployeeDocument, 0, len(rows))
	for _, r := range rows {
		out = append(out, EmployeeDocument{ID: r.ID, Type: r.Type, FileID: r.FileID, FileName: r.FileName, Mime: r.Mime,
			SizeBytes: r.SizeBytes, VerifiedBy: r.VerifiedBy, VerifiedByName: r.VerifiedByName, VerifiedAt: r.VerifiedAt,
			CreatedAt: r.CreatedAt})
	}
	return out, nil
}

func documentIn(list []EmployeeDocument, id uuid.UUID) EmployeeDocument {
	for _, d := range list {
		if d.ID == id {
			return d
		}
	}
	return EmployeeDocument{}
}

// ListDocuments returns an employee's documents, oldest first.
func (s *Service) ListDocuments(ctx context.Context, p *auth.Principal, employeeID uuid.UUID) ([]EmployeeDocument, error) {
	var out []EmployeeDocument
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		if _, err := load(ctx, q, p, employeeID); err != nil {
			return err
		}
		var err error
		out, err = s.documents(ctx, q, p.TenantID, employeeID)
		return err
	})
	return out, err
}

// AddDocument attaches an uploaded employee_document file.
func (s *Service) AddDocument(ctx context.Context, p *auth.Principal, employeeID uuid.UUID, in employeeDocumentRequest, m audit.Meta) (EmployeeDocument, error) {
	if !slices.Contains(EmployeeDocumentTypes, in.Type) {
		return EmployeeDocument{}, fieldErr("type", "oneof", "Unknown document type.")
	}
	fileID, err := uuid.Parse(in.FileID)
	if err != nil {
		return EmployeeDocument{}, fieldErr("file_id", "uuid", "Must be a UUID.")
	}
	var out EmployeeDocument
	err = s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		e, err := load(ctx, q, p, employeeID)
		if err != nil {
			return err
		}
		ok, err := q.HrDocumentFileOK(ctx, sqlc.HrDocumentFileOKParams{TenantID: p.TenantID, FileID: fileID})
		if err != nil {
			return err
		}
		if !ok {
			return errEmpDocFile
		}
		id := uuid.Must(uuid.NewV7())
		if err := q.HrInsertDocument(ctx, sqlc.HrInsertDocumentParams{ID: id, TenantID: p.TenantID, EmployeeID: employeeID,
			Type: in.Type, FileID: fileID, CreatedBy: &p.UserID}); err != nil {
			return err
		}
		list, err := s.documents(ctx, q, p.TenantID, employeeID)
		if err != nil {
			return err
		}
		out = documentIn(list, id)
		return s.recordAudit(ctx, tx, p, "hr.document.add", "employee_document", id, e.BranchID, nil, out, m)
	})
	return out, err
}

func (s *Service) documentChange(ctx context.Context, p *auth.Principal, employeeID, id uuid.UUID,
	fn func(context.Context, pgx.Tx, *sqlc.Queries, EmployeeResponse, sqlc.EmployeeDocument) error) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		e, err := load(ctx, q, p, employeeID)
		if err != nil {
			return err
		}
		d, err := q.HrGetDocument(ctx, sqlc.HrGetDocumentParams{TenantID: p.TenantID, EmployeeID: employeeID, ID: id})
		if database.IsNoRows(err) {
			return errEmpDocument
		} else if err != nil {
			return err
		}
		return fn(ctx, tx, q, e, d)
	})
}

// VerifyDocument records who checked the original (the first verification stands).
func (s *Service) VerifyDocument(ctx context.Context, p *auth.Principal, employeeID, id uuid.UUID, m audit.Meta) (EmployeeDocument, error) {
	var out EmployeeDocument
	err := s.documentChange(ctx, p, employeeID, id, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries, e EmployeeResponse, d sqlc.EmployeeDocument) error {
		if d.VerifiedAt == nil {
			now := s.clock.Now()
			if err := q.HrVerifyDocument(ctx, sqlc.HrVerifyDocumentParams{VerifiedBy: &p.UserID, VerifiedAt: &now,
				TenantID: p.TenantID, ID: id}); err != nil {
				return err
			}
			if err := s.recordAudit(ctx, tx, p, "hr.document.verify", "employee_document", id, e.BranchID, nil,
				map[string]any{"type": d.Type, "file_id": d.FileID}, m); err != nil {
				return err
			}
		}
		list, err := s.documents(ctx, q, p.TenantID, employeeID)
		out = documentIn(list, id)
		return err
	})
	return out, err
}

// RemoveDocument detaches a document; the file can then be deleted through /files.
func (s *Service) RemoveDocument(ctx context.Context, p *auth.Principal, employeeID, id uuid.UUID, m audit.Meta) error {
	return s.documentChange(ctx, p, employeeID, id, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries, e EmployeeResponse, d sqlc.EmployeeDocument) error {
		if err := q.HrDeleteDocument(ctx, sqlc.HrDeleteDocumentParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return s.recordAudit(ctx, tx, p, "hr.document.remove", "employee_document", id, e.BranchID,
			map[string]any{"type": d.Type, "file_id": d.FileID}, nil, m)
	})
}

// ── Exit ──

func exitOut(r sqlc.HrGetExitRow) Exit {
	return Exit{Kind: r.Kind, NoticeDate: fromPG(r.NoticeDate), LastWorkingDay: fromPG(r.LastWorkingDay), Reason: r.Reason,
		SettlementStatus: r.SettlementStatus, SettlementNote: r.SettlementNote, SettledByName: r.SettledByName,
		SettledAt: r.SettledAt, RecordedByName: r.RecordedByName, CreatedAt: r.CreatedAt}
}

func (s *Service) getExit(ctx context.Context, q *sqlc.Queries, p *auth.Principal, employeeID uuid.UUID) (sqlc.HrGetExitRow, error) {
	r, err := q.HrGetExit(ctx, sqlc.HrGetExitParams{TenantID: p.TenantID, EmployeeID: employeeID})
	if database.IsNoRows(err) {
		return r, errExit
	}
	return r, err
}

// GetExit returns the employee's recorded exit.
func (s *Service) GetExit(ctx context.Context, p *auth.Principal, employeeID uuid.UUID) (Exit, error) {
	var out Exit
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		if _, err := load(ctx, q, p, employeeID); err != nil {
			return err
		}
		r, err := s.getExit(ctx, q, p, employeeID)
		out = exitOut(r)
		return err
	})
	return out, err
}

// RecordExit marks someone as leaving: status resigned (terminated for a termination), exit date = last working day,
// running contracts end on it, and leave that starts after it is cancelled (approved days go back).
func (s *Service) RecordExit(ctx context.Context, p *auth.Principal, employeeID uuid.UUID, in exitRequest, m audit.Meta) (Exit, error) {
	last, err := mustDate("last_working_day", in.LastWorkingDay)
	if err != nil {
		return Exit{}, err
	}
	notice, err := optDate("notice_date", in.NoticeDate)
	if err != nil {
		return Exit{}, err
	}
	if notice != nil && notice.After(last) {
		return Exit{}, fieldErr("notice_date", "before", "Notice can't be given after the last working day.")
	}
	var out Exit
	err = s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		e, err := load(ctx, q, p, employeeID)
		if err != nil {
			return err
		}
		if e.Status == "resigned" || e.Status == "terminated" {
			return errAlreadyExited
		}
		if last.Before(e.JoiningDate.Time) {
			return fieldErr("last_working_day", "after", "The last working day can't be before the joining date.")
		}
		if err := q.HrInsertExit(ctx, sqlc.HrInsertExitParams{ID: uuid.Must(uuid.NewV7()), TenantID: p.TenantID,
			EmployeeID: employeeID, Kind: in.Kind, NoticeDate: pgDate(notice), LastWorkingDay: pgDate(&last),
			Reason: trimPtr(in.Reason), PreviousStatus: e.Status, RecordedBy: &p.UserID}); err != nil {
			if _, dup := database.IsUniqueViolation(err); dup {
				return errAlreadyExited
			}
			return err
		}
		status := "resigned"
		if in.Kind == "termination" {
			status = "terminated"
		}
		if err := q.SetEmployeeStatus(ctx, sqlc.SetEmployeeStatusParams{Status: status, ExitDate: pgDate(&last),
			UpdatedBy: &p.UserID, TenantID: p.TenantID, ID: employeeID}); err != nil {
			return err
		}
		if err := q.HrEndOpenContracts(ctx, sqlc.HrEndOpenContractsParams{EndDate: pgDate(&last), TenantID: p.TenantID,
			EmployeeID: employeeID}); err != nil {
			return err
		}
		ids, err := q.HrLeaveAfter(ctx, sqlc.HrLeaveAfterParams{TenantID: p.TenantID, EmployeeID: &employeeID, After: pgDate(&last)})
		if err != nil {
			return err
		}
		for _, id := range ids {
			r, err := fetchRequest(ctx, q, p, id, true)
			if err != nil {
				return err
			}
			if r.Status == "approved" {
				if err := s.takeLeave(ctx, tx, q, p, r, -1); err != nil {
					return err
				}
			}
			if _, err := s.markCancelled(ctx, tx, q, p, r, m); err != nil {
				return err
			}
		}
		row, err := s.getExit(ctx, q, p, employeeID)
		if err != nil {
			return err
		}
		out = exitOut(row)
		out.LeaveCancelled = len(ids)
		return s.recordAudit(ctx, tx, p, "hr.employee.exit", "employee", e.ID, e.BranchID,
			map[string]any{"status": e.Status}, map[string]any{"status": status, "exit": out}, m)
	})
	return out, err
}

// SetSettlement records the final settlement state (settled / waived, or back to pending).
func (s *Service) SetSettlement(ctx context.Context, p *auth.Principal, employeeID uuid.UUID, in settlementRequest, m audit.Meta) (Exit, error) {
	var out Exit
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		e, err := load(ctx, q, p, employeeID)
		if err != nil {
			return err
		}
		before, err := s.getExit(ctx, q, p, employeeID)
		if err != nil {
			return err
		}
		var by *uuid.UUID
		var at *time.Time
		if in.Status != "pending" {
			now := s.clock.Now()
			by, at = &p.UserID, &now
		}
		if err := q.HrSettleExit(ctx, sqlc.HrSettleExitParams{SettlementStatus: in.Status, SettlementNote: trimPtr(in.Note),
			SettledBy: by, SettledAt: at, TenantID: p.TenantID, EmployeeID: employeeID}); err != nil {
			return err
		}
		row, err := s.getExit(ctx, q, p, employeeID)
		if err != nil {
			return err
		}
		out = exitOut(row)
		return s.recordAudit(ctx, tx, p, "hr.exit.settlement", "employee", employeeID, e.BranchID,
			map[string]any{"settlement_status": before.SettlementStatus}, map[string]any{"settlement_status": out.SettlementStatus,
				"note": out.SettlementNote}, m)
	})
	return out, err
}

// UndoExit removes an exit recorded by mistake (or a rejoining before settlement): the previous status comes back and
// the exit date clears. Contracts ended by the exit and cancelled leave stay as they are.
func (s *Service) UndoExit(ctx context.Context, p *auth.Principal, employeeID uuid.UUID, m audit.Meta) (EmployeeResponse, error) {
	var out EmployeeResponse
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		e, err := load(ctx, q, p, employeeID)
		if err != nil {
			return err
		}
		x, err := s.getExit(ctx, q, p, employeeID)
		if err != nil {
			return err
		}
		if x.SettlementStatus != "pending" {
			return errExitSettled
		}
		if err := q.HrDeleteExit(ctx, sqlc.HrDeleteExitParams{TenantID: p.TenantID, EmployeeID: employeeID}); err != nil {
			return err
		}
		if err := q.SetEmployeeStatus(ctx, sqlc.SetEmployeeStatusParams{Status: x.PreviousStatus, UpdatedBy: &p.UserID,
			TenantID: p.TenantID, ID: employeeID}); err != nil {
			return err
		}
		if out, err = load(ctx, q, p, employeeID); err != nil {
			return err
		}
		return s.recordAudit(ctx, tx, p, "hr.exit.undo", "employee", employeeID, e.BranchID,
			map[string]any{"status": e.Status, "exit": exitOut(x)}, map[string]any{"status": out.Status}, m)
	})
	return out, err
}
