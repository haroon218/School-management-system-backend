package activities

import (
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
)

// Achievement and house point handlers (D069).

func (h *handler) achievements(w http.ResponseWriter, r *http.Request) {
	qs := r.URL.Query()
	f := AchievementFilter{Level: qs.Get("level"), Category: qs.Get("category"), Q: strings.TrimSpace(qs.Get("q"))}
	var err error
	if f.StudentID, err = queryUUID(r, "student_id"); err == nil {
		if f.YearID, err = queryUUID(r, "academic_year_id"); err == nil {
			f.EventID, err = queryUUID(r, "event_id")
		}
	}
	var out []Achievement
	if err == nil {
		out, err = h.svc.Achievements(r.Context(), auth.MustPrincipal(r.Context()), f)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) createAchievement(w http.ResponseWriter, r *http.Request) {
	var in achievementRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.CreateAchievement(r.Context(), auth.MustPrincipal(r.Context()), in, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) updateAchievement(w http.ResponseWriter, r *http.Request) {
	withBody(w, r, errAchievement, http.StatusOK, func(p *auth.Principal, id uuid.UUID, in achievementRequest, m audit.Meta) (Achievement, error) {
		return h.svc.UpdateAchievement(r.Context(), p, id, in, m)
	})
}

func (h *handler) deleteAchievement(w http.ResponseWriter, r *http.Request) {
	remove(w, r, errAchievement, func(p *auth.Principal, id uuid.UUID, m audit.Meta) error {
		return h.svc.DeleteAchievement(r.Context(), p, id, m)
	})
}

func (h *handler) myAchievements(w http.ResponseWriter, r *http.Request) {
	sid, err := studentParam(r)
	var out []Achievement
	if err == nil {
		out, err = h.svc.MyAchievements(r.Context(), auth.MustPrincipal(r.Context()), sid)
	}
	reply(w, r, http.StatusOK, out, err)
}

// yearParam reads the required ?academic_year_id=.
func yearParam(r *http.Request) (uuid.UUID, error) {
	id, err := queryUUID(r, "academic_year_id")
	if err == nil && id == nil {
		err = apperr.BadRequest("missing_academic_year_id", "academic_year_id is required.")
	}
	if err != nil {
		return uuid.Nil, err
	}
	return *id, nil
}

func (h *handler) standings(w http.ResponseWriter, r *http.Request) {
	y, err := yearParam(r)
	var out []HouseStanding
	if err == nil {
		out, err = h.svc.Standings(r.Context(), auth.MustPrincipal(r.Context()), y)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) pointsLog(w http.ResponseWriter, r *http.Request) {
	y, err := yearParam(r)
	var house *uuid.UUID
	if err == nil {
		house, err = queryUUID(r, "house_id")
	}
	var out []HousePoints
	if err == nil {
		out, err = h.svc.PointsLog(r.Context(), auth.MustPrincipal(r.Context()), y, house)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) awardPoints(w http.ResponseWriter, r *http.Request) {
	var in housePointsRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	id, err := h.svc.AwardPoints(r.Context(), auth.MustPrincipal(r.Context()), in, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, map[string]uuid.UUID{"id": id}, err)
}

func (h *handler) removePoints(w http.ResponseWriter, r *http.Request) {
	remove(w, r, errHousePoints, func(p *auth.Principal, id uuid.UUID, m audit.Meta) error {
		return h.svc.RemovePoints(r.Context(), p, id, m)
	})
}
