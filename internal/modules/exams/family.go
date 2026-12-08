package exams

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// MyResult is a published result as a family lists it.
type MyResult struct {
	ID          uuid.UUID  `json:"id"`
	Kind        string     `json:"kind"` // exam | aggregation (a term or year result)
	Title       string     `json:"title"`
	YearName    string     `json:"year_name"`
	ClassName   string     `json:"class_name"`
	Percentage  Score      `json:"percentage"`
	Grade       string     `json:"grade"`
	Result      string     `json:"result"`
	SectionRank *int32     `json:"section_rank"`
	PublishedAt *time.Time `json:"published_at"`
	// AcknowledgedAt is when a guardian confirmed seeing the report card (E7).
	AcknowledgedAt *time.Time `json:"acknowledged_at"`
}

// MyResults lists a guardian's child's published results, latest first.
func (s *Service) MyResults(ctx context.Context, p *auth.Principal, studentID uuid.UUID) ([]MyResult, error) {
	out := []MyResult{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		ok, err := q.ResGuardianOf(ctx, sqlc.ResGuardianOfParams{TenantID: p.TenantID, StudentID: studentID, UserID: &p.UserID})
		if err != nil {
			return err
		}
		if !ok {
			return apperr.NotFound("Student")
		}
		rows, err := q.ResMyList(ctx, sqlc.ResMyListParams{TenantID: p.TenantID, StudentID: studentID})
		for _, r := range rows {
			kind := "aggregation"
			if r.IsExam {
				kind = "exam"
			}
			out = append(out, MyResult{ID: r.ID, Kind: kind, Title: r.Title, YearName: r.YearName, ClassName: r.ClassName,
				Percentage: Score(r.PctX100), Grade: r.Grade, Result: r.Result, SectionRank: optRank(r.SectionRank),
				PublishedAt: r.PublishedAt, AcknowledgedAt: r.AcknowledgedAt})
		}
		return err
	})
	return out, err
}

// StudentResults lists one student's published results for staff who may view results (student profile).
func (s *Service) StudentResults(ctx context.Context, p *auth.Principal, studentID uuid.UUID) ([]MyResult, error) {
	out := []MyResult{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.ResMyList(ctx, sqlc.ResMyListParams{TenantID: p.TenantID, StudentID: studentID})
		for _, r := range rows {
			kind := "aggregation"
			if r.IsExam {
				kind = "exam"
			}
			out = append(out, MyResult{ID: r.ID, Kind: kind, Title: r.Title, YearName: r.YearName, ClassName: r.ClassName,
				Percentage: Score(r.PctX100), Grade: r.Grade, Result: r.Result, SectionRank: optRank(r.SectionRank),
				PublishedAt: r.PublishedAt, AcknowledgedAt: r.AcknowledgedAt})
		}
		return err
	})
	return out, err
}

// myResult checks the result is published and the caller is a guardian of its student; it returns the result's
// source read without branch limits.
func (s *Service) myResult(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (*auth.Principal, sqlc.ResSourceRow, error) {
	all := &auth.Principal{TenantID: p.TenantID, UserID: p.UserID}
	own, err := q.ResOwner(ctx, sqlc.ResOwnerParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) || (err == nil && !own.Published) {
		return all, sqlc.ResSourceRow{}, errResult
	}
	if err != nil {
		return all, sqlc.ResSourceRow{}, err
	}
	ok, err := q.ResGuardianOf(ctx, sqlc.ResGuardianOfParams{TenantID: p.TenantID, StudentID: own.StudentID, UserID: &p.UserID})
	if err != nil {
		return all, sqlc.ResSourceRow{}, err
	}
	if !ok {
		return all, sqlc.ResSourceRow{}, errResult
	}
	src, err := s.resultSource(ctx, q, all, id)
	return all, src, err
}

// MyResult returns one of a child's published results with its subjects.
func (s *Service) MyResult(ctx context.Context, p *auth.Principal, id uuid.UUID) (StudentResult, error) {
	var out StudentResult
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		all, src, err := s.myResult(ctx, q, p, id)
		if err != nil {
			return err
		}
		out, err = s.oneResult(ctx, q, all, src)
		return err
	})
	return out, err
}

// MyReportCard returns a child's report card for a published result.
func (s *Service) MyReportCard(ctx context.Context, p *auth.Principal, id uuid.UUID) (ReportCard, error) {
	var out ReportCard
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		all, src, err := s.myResult(ctx, q, p, id)
		if err != nil {
			return err
		}
		cards, err := s.reportCards(ctx, q, all, src.ExamID, src.AggregationID, uuid.Nil, id)
		if err != nil {
			return err
		}
		if len(cards) == 0 {
			return errResult
		}
		out = cards[0]
		return nil
	})
	return out, err
}

// MyReportCardPDF renders a child's report card.
func (s *Service) MyReportCardPDF(ctx context.Context, p *auth.Principal, id uuid.UUID) ([]byte, string, error) {
	card, err := s.MyReportCard(ctx, p, id)
	if err != nil {
		return nil, "", err
	}
	b, err := s.renderCards(ctx, []ReportCard{card})
	return b, fileName(card.Title, card.Result.FullName), err
}
