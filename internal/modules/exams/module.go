package exams

import (
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/deps"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
	"github.com/haroon218/school-management-system-backend/internal/core/jobs"
)

// Module wires the Exams module (M10, 2.3–2.4).
type Module struct {
	Service *Service
	h       *handler
}

// New builds the module. notify tells guardians about published results (may be nil).
func New(d deps.Deps, notify Notifier, dues Dues) *Module {
	svc := &Service{db: d.DB, clock: d.Clock, pdf: d.PDF, notify: notify, dues: dues, store: d.Storage,
		appURL: d.Cfg.AppBaseURL}
	if d.Jobs != nil {
		jobs.Register(d.Jobs, &remindWorker{svc: svc})
		jobs.Every(d.Jobs, remindEvery, remindArgs{})
	}
	return &Module{Service: svc, h: &handler{svc: svc}}
}

// PublicRoutes mounts admit card verification: /public/verify-admit/{school}/{code} (E4).
func (m *Module) PublicRoutes(r chi.Router) {
	r.With(httpx.RateLimit(30, time.Minute)).Get("/public/verify-admit/{school}/{code}", m.h.verifyAdmit)
}

// Routes mounts /exams.
func (m *Module) Routes(r chi.Router) {
	view := auth.Require(httpx.Error, permView, permManage)
	manage := auth.Require(httpx.Error, permManage)
	setupView := auth.Require(httpx.Error, permView, permManage, permSetup)
	setup := auth.Require(httpx.Error, permSetup)
	marks := auth.Require(httpx.Error, permEnter, permApprove, permManage)
	enter := auth.Require(httpx.Error, permEnter, permApprove)
	approve := auth.Require(httpx.Error, permApprove)
	approveOrManage := auth.Require(httpx.Error, permApprove, permManage)
	results := auth.Require(httpx.Error, permResultsView, permResultsManage)
	manageResults := auth.Require(httpx.Error, permResultsManage)
	remark := auth.Require(httpx.Error, permResultsRemark, permResultsManage)
	remarkView := auth.Require(httpx.Error, permResultsRemark, permResultsManage, permSetup)
	questions := auth.Require(httpx.Error, permQuestions)
	r.Route("/exams", func(r chi.Router) {
		r.With(view).Get("/lookups", m.h.lookups)
		r.With(setupView).Get("/grading-scales", m.h.scales)
		r.With(setup).Post("/grading-scales", m.h.createScale)
		r.With(setup).Put("/grading-scales/{id}", m.h.updateScale)
		r.With(setup).Delete("/grading-scales/{id}", m.h.deleteScale)
		r.With(setupView).Get("/result-rules", m.h.ruleSets)
		r.With(setup).Post("/result-rules", m.h.createRuleSet)
		r.With(setup).Put("/result-rules/{id}", m.h.updateRuleSet)
		r.With(setup).Delete("/result-rules/{id}", m.h.deleteRuleSet)
		r.With(setupView).Get("/report-card-layouts", m.h.layouts)
		r.With(setup).Post("/report-card-layouts", m.h.saveLayout(true))
		r.With(setup).Put("/report-card-layouts/{id}", m.h.saveLayout(false))
		r.With(setup).Delete("/report-card-layouts/{id}", m.h.deleteLayout)
		r.With(remarkView).Get("/remark-bank", m.h.remarkBank)
		r.With(setup).Post("/remark-bank", m.h.saveBankRemark(true))
		r.With(setup).Put("/remark-bank/{id}", m.h.saveBankRemark(false))
		r.With(setup).Delete("/remark-bank/{id}", m.h.deleteBankRemark)
		r.With(questions).Get("/questions", m.h.questions)
		r.With(questions).Get("/questions/chapters", m.h.chapters)
		r.With(questions).Post("/questions", m.h.saveQuestion(true))
		r.With(questions).Put("/questions/{id}", m.h.saveQuestion(false))
		r.With(questions).Delete("/questions/{id}", m.h.deleteQuestion)
		r.With(questions).Get("/question-papers", m.h.papers)
		r.With(questions).Post("/question-papers/generate", m.h.generatePaper)
		r.With(questions).Post("/question-papers", m.h.savePaper(true))
		r.With(questions).Get("/question-papers/{id}", m.h.paper)
		r.With(questions).Put("/question-papers/{id}", m.h.savePaper(false))
		r.With(questions).Delete("/question-papers/{id}", m.h.deletePaper)
		r.With(questions).Get("/question-papers/{id}/paper.pdf", m.h.paperPDF)
		r.With(setupView).Get("/assessment-types", m.h.types)
		r.With(setup).Post("/assessment-types", m.h.createType)
		r.With(setup).Put("/assessment-types/{id}", m.h.updateType)
		r.With(setup).Delete("/assessment-types/{id}", m.h.deleteType)
		r.With(marks).Get("/mark-sheets", m.h.sheets)
		r.With(marks).Get("/papers/{id}/sections/{sectionId}", m.h.sheet)
		r.With(enter).Put("/papers/{id}/sections/{sectionId}", m.h.saveMarks)
		r.With(enter).Post("/papers/{id}/sections/{sectionId}/submit", m.h.submit)
		r.With(approve).Post("/papers/{id}/sections/{sectionId}/approve", m.h.approve)
		r.With(enter).Post("/papers/{id}/sections/{sectionId}/unlock-request", m.h.requestUnlock)
		r.With(approve).Post("/papers/{id}/sections/{sectionId}/unlock-request/decline", m.h.declineUnlock)
		r.With(enter).Post("/papers/{id}/sections/{sectionId}/import", m.h.importMarks)
		r.With(marks).Get("/papers/{id}/sections/{sectionId}/template.csv", m.h.importTemplate("csv"))
		r.With(marks).Get("/papers/{id}/sections/{sectionId}/template.xlsx", m.h.importTemplate("xlsx"))
		r.With(approve).Get("/papers/{id}/moderations", m.h.moderations)
		r.With(approve).Post("/papers/{id}/moderations", m.h.moderate)
		r.With(approve).Post("/papers/{id}/moderations/undo", m.h.undoModeration)
		r.With(approveOrManage).Post("/{id}/marks-reminders", m.h.remind)
		r.With(approve).Post("/papers/{id}/sections/{sectionId}/return", m.h.returnSheet)
		r.With(marks).Get("/rechecks", m.h.rechecks)
		r.With(marks).Post("/rechecks/{id}/review", m.h.startRecheck)
		r.With(marks).Post("/rechecks/{id}/resolve", m.h.resolveRecheck)
		r.With(manageResults).Put("/{id}/recheck-settings", m.h.setRecheckWindow)
		r.With(results).Get("/students/{id}/results", m.h.studentResults)
		r.With(results).Get("/students/{id}/transcript", m.h.studentTranscript)
		r.With(results).Get("/students/{id}/transcript.pdf", m.h.studentTranscriptPDF)
		r.With(results).Get("/cumulative", m.h.sectionCumulative)
		r.With(manageResults).Put("/aggregations/{id}/kind", m.h.setAggregationKind)
		r.With(results).Get("/results/{id}", m.h.result)
		r.With(remark).Put("/results/remarks", m.h.bulkRemarks)
		r.With(remark).Put("/results/{id}/remarks", m.h.setRemarks)
		r.With(results).Get("/results/{id}/report-card", m.h.reportCard)
		r.With(results).Get("/results/{id}/report-card.pdf", m.h.reportCardPDF)
		r.With(results).Get("/co-scholastic", m.h.coScholastic)
		r.With(remark).Put("/co-scholastic", m.h.saveCoScholastic)
		r.With(results).Get("/aggregations/{id}/report-cards.pdf", m.h.sectionCardsPDF(false))
		r.With(results).Get("/aggregations/{id}/promotion", m.h.promotion)
		r.With(manageResults).Put("/aggregations/{id}/report-cards/issue-date", m.h.issueDate(false))
		r.With(results).Get("/aggregations", m.h.aggregations)
		r.With(manageResults).Post("/aggregations", m.h.createAggregation)
		r.With(manageResults).Put("/aggregations/{id}", m.h.updateAggregation)
		r.With(manageResults).Delete("/aggregations/{id}", m.h.deleteAggregation)
		r.With(results).Get("/aggregations/{id}/results", m.h.aggregationResults)
		r.With(manageResults).Post("/aggregations/{id}/compute", m.h.computeAggregation)
		for _, a := range []string{"publish", "unpublish", "lock"} {
			r.With(manageResults).Post("/aggregations/{id}/"+a, m.h.aggregationAction(a))
		}
		r.With(view).Get("/", m.h.list)
		r.With(manage).Post("/", m.h.create)
		r.With(view).Get("/{id}", m.h.get)
		r.With(manage).Put("/{id}", m.h.update)
		r.With(manage).Delete("/{id}", m.h.delete)
		r.With(manage).Post("/{id}/status", m.h.setStatus)
		r.With(manage).Put("/{id}/papers", m.h.savePapers)
		r.With(view).Get("/{id}/date-sheet/checks", m.h.dateSheetChecks)
		r.With(manage).Post("/{id}/date-sheet/notify", m.h.notifyDateSheet)
		r.With(view).Get("/{id}/seating", m.h.seating)
		r.With(manage).Put("/{id}/seating/rooms", m.h.saveSeatingRooms)
		r.With(manage).Post("/{id}/seating/generate", m.h.generateSeating)
		r.With(manage).Delete("/{id}/seating", m.h.clearSeating)
		r.With(view).Get("/{id}/invigilation", m.h.roster)
		r.With(manage).Post("/{id}/invigilation/auto", m.h.autoInvigilate)
		r.With(view).Get("/{id}/candidates", m.h.candidates)
		r.With(manage).Put("/{id}/candidates", m.h.saveCandidates)
		r.With(manage).Post("/{id}/candidates/from-parent", m.h.candidatesFromParent)
		r.With(view).Get("/{id}/admit-cards", m.h.admitCards)
		r.With(view).Get("/{id}/admit-cards.pdf", m.h.admitCardsPDF)
		r.With(manage).Put("/{id}/admit-cards/instructions", m.h.admitInstructions)
		r.With(manage).Post("/{id}/admit-cards/release", m.h.releaseAdmit(true))
		r.With(manage).Post("/{id}/admit-cards/hold", m.h.releaseAdmit(false))
		r.With(approve).Post("/{id}/approve-all", m.h.approveAll)
		r.With(results).Get("/{id}/results", m.h.examResults)
		r.With(results).Get("/{id}/analysis", m.h.analysis)
		r.With(results).Get("/{id}/report-cards.pdf", m.h.sectionCardsPDF(true))
		r.With(manageResults).Put("/{id}/report-cards/issue-date", m.h.issueDate(true))
		r.With(manageResults).Post("/{id}/results/compute", m.h.computeExam)
		for _, a := range []string{"publish", "unpublish", "lock", "reopen"} {
			r.With(manageResults).Post("/{id}/results/"+a, m.h.examResultAction(a))
		}
	})
	// Families: their own children's published results and report cards (guardianship is checked per child).
	r.Get("/my/exams", m.h.myExams)
	r.Get("/my/exams/{id}/admit-card.pdf", m.h.myAdmitCard)
	r.Get("/my/results", m.h.myResults)
	r.Get("/my/results/{id}", m.h.myResult)
	r.Get("/my/results/{id}/report-card", m.h.myReportCard)
	r.Get("/my/results/{id}/report-card.pdf", m.h.myReportCardPDF)
	r.With(httpx.RateLimit(30, time.Minute)).Post("/my/results/{id}/acknowledge", m.h.acknowledge)
	r.Get("/my/results/{id}/rechecks", m.h.myRechecks)
	r.Get("/my/students/{id}/transcript", m.h.myTranscript)
	r.Get("/my/students/{id}/transcript.pdf", m.h.myTranscriptPDF)
	r.With(httpx.RateLimit(10, time.Minute)).Post("/my/results/{id}/rechecks", m.h.requestRechecks)
	r.With(httpx.RateLimit(10, time.Minute)).Post("/my/rechecks/{id}/cancel", m.h.cancelMyRecheck)
}
