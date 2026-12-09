package attendance

import (
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
)

type handler struct{ svc *Service }

func reply[T any](w http.ResponseWriter, r *http.Request, out T, err error) {
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, out)
}

func pathID(r *http.Request, what string) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return uuid.Nil, apperr.NotFound(what)
	}
	return id, nil
}

func queryUUID(r *http.Request, key string, required bool) (*uuid.UUID, error) {
	s := r.URL.Query().Get(key)
	if s == "" {
		if required {
			return nil, apperr.BadRequest("missing_"+key, key+" is required.")
		}
		return nil, nil
	}
	id, err := uuid.Parse(s)
	if err != nil {
		return nil, apperr.BadRequest("invalid_"+key, key+" must be a UUID.")
	}
	return &id, nil
}

func queryDate(r *http.Request) (*time.Time, error) {
	s := r.URL.Query().Get("date")
	if s == "" {
		return nil, nil
	}
	d, err := time.Parse(time.DateOnly, s)
	if err != nil {
		return nil, apperr.BadRequest("invalid_date", "date must be YYYY-MM-DD.")
	}
	return &d, nil
}

func records(in []markRecordRequest, staff bool) []MarkRecord {
	out := make([]MarkRecord, len(in))
	for i, r := range in {
		raw := r.StudentID
		if staff {
			raw = r.EmployeeID
		}
		id, _ := uuid.Parse(raw)
		out[i] = MarkRecord{ID: id, Status: r.Status}
		if staff {
			out[i].EarlyLeave, out[i].OvertimeMinutes = r.EarlyLeave, r.OvertimeMinutes
		}
		if r.Remarks != nil {
			out[i].Remarks = *r.Remarks
		}
	}
	return out
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func (h *handler) sectionDay(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "Section")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	date, err := queryDate(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	period, err := queryUUID(r, "period_id", false)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.SectionDay(r.Context(), auth.MustPrincipal(r.Context()), id, date, period)
	reply(w, r, out, err)
}

func (h *handler) mark(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "Section")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var req markRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	date, _ := time.Parse(time.DateOnly, req.Date)
	var period *uuid.UUID
	if req.PeriodID != "" {
		pid, _ := uuid.Parse(req.PeriodID)
		period = &pid
	}
	out, err := h.svc.Mark(r.Context(), auth.MustPrincipal(r.Context()), id, MarkInput{
		Date: date, PeriodID: period, DefaultStatus: orDefault(req.DefaultStatus, "present"), Records: records(req.Records, false),
	}, audit.MetaFrom(r))
	reply(w, r, out, err)
}

func (h *handler) register(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "Section")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	month, err := time.Parse("2006-01", r.URL.Query().Get("month"))
	if err != nil {
		httpx.Error(w, r, apperr.BadRequest("invalid_month", "month must be YYYY-MM."))
		return
	}
	out, err := h.svc.MonthlyRegister(r.Context(), auth.MustPrincipal(r.Context()), id, month)
	if err == nil && strings.HasSuffix(r.URL.Path, ".csv") {
		name := strings.ToLower(strings.ReplaceAll(out.Section.ClassName+"-"+out.Section.Name, " ", "-"))
		httpx.SendCSV(w, "attendance-"+name+"-"+out.Month+".csv", registerRows(out))
		return
	}
	reply(w, r, out, err)
}

func (h *handler) student(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "Student")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	year, err := queryUUID(r, "academic_year_id", false)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.StudentSummary(r.Context(), auth.MustPrincipal(r.Context()), id, year)
	reply(w, r, out, err)
}

func (h *handler) daily(w http.ResponseWriter, r *http.Request) {
	branch, err := queryUUID(r, "branch_id", true)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	date, err := queryDate(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.Daily(r.Context(), auth.MustPrincipal(r.Context()), *branch, date)
	reply(w, r, out, err)
}

func (h *handler) staffDay(w http.ResponseWriter, r *http.Request) {
	branch, err := queryUUID(r, "branch_id", true)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	date, err := queryDate(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.StaffDay(r.Context(), auth.MustPrincipal(r.Context()), *branch, date)
	reply(w, r, out, err)
}

func (h *handler) markStaff(w http.ResponseWriter, r *http.Request) {
	var req staffMarkRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	var fe []apperr.FieldError
	for i, rec := range req.Records {
		if rec.EmployeeID == "" {
			fe = append(fe, apperr.FieldError{Field: "records." + strconv.Itoa(i) + ".employee_id", Code: "required", Message: "Required."})
		}
		if !slices.Contains(StaffStatuses, rec.Status) {
			fe = append(fe, apperr.FieldError{Field: "records." + strconv.Itoa(i) + ".status", Code: "oneof", Message: "Not a staff status."})
		}
		if (rec.EarlyLeave || rec.OvertimeMinutes > 0) && (rec.Status == "absent" || rec.Status == "leave") {
			fe = append(fe, apperr.FieldError{Field: "records." + strconv.Itoa(i) + ".status", Code: "not_present",
				Message: "Early leaving and overtime need someone who came in."})
		}
	}
	if fe != nil {
		httpx.Error(w, r, apperr.Validation(fe))
		return
	}
	branch, _ := uuid.Parse(req.BranchID)
	date, _ := time.Parse(time.DateOnly, req.Date)
	out, err := h.svc.MarkStaff(r.Context(), auth.MustPrincipal(r.Context()), branch, MarkInput{
		Date: date, DefaultStatus: orDefault(req.DefaultStatus, "present"), Records: records(req.Records, true),
	}, audit.MetaFrom(r))
	reply(w, r, out, err)
}

func (h *handler) myAttendance(w http.ResponseWriter, r *http.Request) {
	id, err := queryUUID(r, "student_id", true)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.MyAttendance(r.Context(), auth.MustPrincipal(r.Context()), *id, r.URL.Query().Get("month"))
	reply(w, r, out, err)
}
