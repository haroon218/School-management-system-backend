package exams

import (
	"bytes"
	"cmp"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"html/template"
	"math/rand/v2"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Question bank and paper generator (E8, D101): questions by subject, class level, chapter, topic, type and
// difficulty with their answers; a blueprint picks questions into sections; papers print with an answer key.

const permQuestions = "exams.questions.manage"

const (
	maxQuestions        = 20000
	maxQuestionList     = 500
	maxGeneratorPool    = 5000
	maxPapers           = 2000
	maxPaperSections    = 10
	maxPaperQuestions   = 200
	maxRulesPerSection  = 10
	maxRuleCount        = 100
	maxQuestionBody     = 4000
	maxQuestionAnswer   = 4000
	maxOptionText       = 500
	maxChapterLen       = 80
	maxPaperName        = 120
	maxPaperInstruction = 1000
	maxSectionNote      = 300
	minMCQOptions       = 2
	maxMCQOptions       = 6
)

// Question types and difficulties.
const (
	QTypeMCQ       = "mcq"
	QTypeTrueFalse = "true_false"
	QTypeShort     = "short"
	QTypeLong      = "long"
	QTypeFillBlank = "fill_blank"

	QEasy   = "easy"
	QMedium = "medium"
	QHard   = "hard"

	QActive   = "active"
	QArchived = "archived"

	QPaperDraft = "draft"
	QPaperFinal = "final"
)

var (
	questionTypes = []string{QTypeMCQ, QTypeTrueFalse, QTypeShort, QTypeLong, QTypeFillBlank}
	difficulties  = []string{QEasy, QMedium, QHard}

	errQuestion         = apperr.NotFound("question")
	errQPaper           = apperr.NotFound("question paper")
	errTooManyQuestions = apperr.Conflict("too_many_questions", "The question bank holds up to 20,000 questions.")
	errTooManyPapers    = apperr.Conflict("too_many_papers", "A school can keep up to 2,000 question papers.")
	errPaperFinal       = apperr.Conflict("paper_final", "This paper is final. Move it back to draft to change it.")
)

// QOption is one choice of a multiple-choice question.
type QOption struct {
	Text    string `json:"text"`
	Correct bool   `json:"correct"`
}

// Question is a question in the bank.
type Question struct {
	ID             uuid.UUID  `json:"id"`
	SubjectID      uuid.UUID  `json:"subject_id"`
	SubjectName    string     `json:"subject_name"`
	ClassLevelID   *uuid.UUID `json:"class_level_id"`
	ClassLevelName string     `json:"class_level_name"`
	Chapter        string     `json:"chapter"`
	Topic          string     `json:"topic"`
	Type           string     `json:"type"`
	Difficulty     string     `json:"difficulty"`
	Marks          Score      `json:"marks"`
	Body           string     `json:"body"`
	Options        []QOption  `json:"options"`
	Answer         string     `json:"answer"`
	Status         string     `json:"status"`
	UsedIn         int        `json:"used_in"` // saved papers that use it
	UpdatedAt      time.Time  `json:"updated_at"`
}

// QuestionInput is the body of POST/PUT /exams/questions.
type QuestionInput struct {
	SubjectID    uuid.UUID  `json:"subject_id"`
	ClassLevelID *uuid.UUID `json:"class_level_id"`
	Chapter      string     `json:"chapter"`
	Topic        string     `json:"topic"`
	Type         string     `json:"type"`
	Difficulty   string     `json:"difficulty"`
	Marks        Score      `json:"marks"`
	Body         string     `json:"body"`
	Options      []QOption  `json:"options"`
	Answer       string     `json:"answer"`
	Status       string     `json:"status"` // '' = active
}

// QuestionFilter narrows GET /exams/questions.
type QuestionFilter struct {
	SubjectID    *uuid.UUID
	ClassLevelID *uuid.UUID
	Chapter      string
	Type         string
	Difficulty   string
	Status       string // '' = active; "all" = any
	Search       string
}

// QuestionList is a page of the bank; Truncated says more questions matched than were returned.
type QuestionList struct {
	Items     []Question `json:"items"`
	Truncated bool       `json:"truncated"`
}

// ChapterCount is how many active questions a chapter holds, by topic and difficulty.
type ChapterCount struct {
	Chapter      string         `json:"chapter"`
	Count        int            `json:"count"`
	Topics       []string       `json:"topics"`
	ByDifficulty map[string]int `json:"by_difficulty"`
}

type questionRow struct {
	ID             uuid.UUID
	SubjectID      uuid.UUID
	SubjectName    string
	ClassLevelID   *uuid.UUID
	ClassLevelName string
	Chapter        string
	Topic          string
	Type           string
	Difficulty     string
	MarksX100      int64
	Body           string
	Options        []byte
	Answer         string
	Status         string
	UpdatedAt      time.Time
	UsedIn         int32
}

func questionOf(r questionRow) Question {
	q := Question{ID: r.ID, SubjectID: r.SubjectID, SubjectName: r.SubjectName, ClassLevelID: r.ClassLevelID,
		ClassLevelName: r.ClassLevelName, Chapter: r.Chapter, Topic: r.Topic, Type: r.Type, Difficulty: r.Difficulty,
		Marks: Score(r.MarksX100), Body: r.Body, Options: []QOption{}, Answer: r.Answer, Status: r.Status,
		UsedIn: int(r.UsedIn), UpdatedAt: r.UpdatedAt}
	_ = json.Unmarshal(r.Options, &q.Options)
	if q.Options == nil {
		q.Options = []QOption{}
	}
	return q
}

// checkQuestion trims and validates a question.
func checkQuestion(in *QuestionInput) []apperr.FieldError {
	var errs []apperr.FieldError
	if in.SubjectID == uuid.Nil {
		errs = append(errs, fe("subject_id", "required", "Choose the subject."))
	}
	in.Chapter = strings.TrimSpace(in.Chapter)
	if len([]rune(in.Chapter)) > maxChapterLen {
		errs = append(errs, fe("chapter", "too_long", "Keep the chapter under 80 characters."))
	}
	in.Topic = strings.TrimSpace(in.Topic)
	if len([]rune(in.Topic)) > maxChapterLen {
		errs = append(errs, fe("topic", "too_long", "Keep the topic under 80 characters."))
	}
	if !slices.Contains(questionTypes, in.Type) {
		errs = append(errs, fe("type", "invalid", "Choose the question type."))
	}
	if !slices.Contains(difficulties, in.Difficulty) {
		errs = append(errs, fe("difficulty", "invalid", "Choose easy, medium or hard."))
	}
	if in.Marks < 50 || in.Marks > 10000 {
		errs = append(errs, fe("marks", "range", "Marks must be between 0.5 and 100."))
	}
	in.Body = strings.TrimSpace(in.Body)
	if in.Body == "" || len([]rune(in.Body)) > maxQuestionBody {
		errs = append(errs, fe("body", "invalid", "Write the question in up to 4,000 characters."))
	}
	in.Answer = strings.TrimSpace(in.Answer)
	if len([]rune(in.Answer)) > maxQuestionAnswer {
		errs = append(errs, fe("answer", "too_long", "Keep the answer under 4,000 characters."))
	}
	if in.Status == "" {
		in.Status = QActive
	}
	if in.Status != QActive && in.Status != QArchived {
		errs = append(errs, fe("status", "invalid", "Status is active or archived."))
	}
	switch in.Type {
	case QTypeMCQ:
		opts := make([]QOption, 0, len(in.Options))
		seen := map[string]bool{}
		correct := 0
		for _, o := range in.Options {
			o.Text = strings.TrimSpace(o.Text)
			if o.Text == "" {
				continue
			}
			if len([]rune(o.Text)) > maxOptionText {
				errs = append(errs, fe("options", "too_long", "Keep each option under 500 characters."))
				break
			}
			if seen[strings.ToLower(o.Text)] {
				errs = append(errs, fe("options", "duplicate", "Two options say the same thing."))
				break
			}
			seen[strings.ToLower(o.Text)] = true
			if o.Correct {
				correct++
			}
			opts = append(opts, o)
		}
		in.Options = opts
		if len(opts) < minMCQOptions || len(opts) > maxMCQOptions {
			errs = append(errs, fe("options", "count", "Give between 2 and 6 options."))
		} else if correct == 0 {
			errs = append(errs, fe("options", "no_correct", "Mark the correct option."))
		}
	case QTypeTrueFalse:
		in.Options = []QOption{}
		in.Answer = strings.ToLower(in.Answer)
		if in.Answer != "true" && in.Answer != "false" {
			errs = append(errs, fe("answer", "invalid", "Choose whether the statement is true or false."))
		}
	case QTypeFillBlank:
		in.Options = []QOption{}
		if in.Body != "" && !strings.Contains(in.Body, "__") {
			errs = append(errs, fe("body", "no_blank", "Mark the blank with ___ in the question."))
		}
		if in.Answer == "" {
			errs = append(errs, fe("answer", "required", "Write the word or words that fill the blank."))
		}
	default:
		in.Options = []QOption{}
	}
	return errs
}

// Questions lists the bank (active questions unless Status says otherwise), up to 500 at a time.
func (s *Service) Questions(ctx context.Context, p *auth.Principal, f QuestionFilter) (QuestionList, error) {
	out := QuestionList{Items: []Question{}}
	status := f.Status
	switch status {
	case "":
		status = QActive
	case "all":
		status = ""
	case QActive, QArchived:
	default:
		return out, apperr.Validation([]apperr.FieldError{fe("status", "invalid", "Status is active, archived or all.")})
	}
	if f.Type != "" && !slices.Contains(questionTypes, f.Type) {
		return out, apperr.Validation([]apperr.FieldError{fe("type", "invalid", "Unknown question type.")})
	}
	if f.Difficulty != "" && !slices.Contains(difficulties, f.Difficulty) {
		return out, apperr.Validation([]apperr.FieldError{fe("difficulty", "invalid", "Difficulty is easy, medium or hard.")})
	}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.QbList(ctx, sqlc.QbListParams{TenantID: p.TenantID, SubjectID: f.SubjectID,
			ClassLevelID: f.ClassLevelID, Chapter: strings.TrimSpace(f.Chapter), Type: f.Type, Difficulty: f.Difficulty,
			Status: status, Search: likeEscape(strings.TrimSpace(f.Search)), Lim: maxQuestionList + 1})
		if err != nil {
			return err
		}
		if len(rows) > maxQuestionList {
			rows, out.Truncated = rows[:maxQuestionList], true
		}
		for _, r := range rows {
			out.Items = append(out.Items, questionOf(questionRow(r)))
		}
		return nil
	})
	return out, err
}

// likeEscape keeps % and _ in a search literal.
func likeEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(s)
}

// Chapters lists a subject's chapters with their question counts, for building blueprints.
func (s *Service) Chapters(ctx context.Context, p *auth.Principal, subjectID uuid.UUID, levelID *uuid.UUID) ([]ChapterCount, error) {
	out := []ChapterCount{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.QbChapters(ctx, sqlc.QbChaptersParams{TenantID: p.TenantID, SubjectID: subjectID, ClassLevelID: levelID})
		if err != nil {
			return err
		}
		out = chapterCounts(rows)
		return nil
	})
	return out, err
}

func chapterCounts(rows []sqlc.QbChaptersRow) []ChapterCount {
	out := []ChapterCount{}
	idx := map[string]int{}
	for _, r := range rows {
		key := strings.ToLower(r.Chapter)
		i, ok := idx[key]
		if !ok {
			i = len(out)
			idx[key] = i
			out = append(out, ChapterCount{Chapter: r.Chapter, Topics: []string{}, ByDifficulty: map[string]int{}})
		}
		c := &out[i]
		c.Count += int(r.N)
		c.ByDifficulty[r.Difficulty] += int(r.N)
		if r.Topic != "" && !slices.ContainsFunc(c.Topics, func(t string) bool { return strings.EqualFold(t, r.Topic) }) {
			c.Topics = append(c.Topics, r.Topic)
		}
	}
	return out
}

// SaveQuestion adds (id nil) or edits a question.
func (s *Service) SaveQuestion(ctx context.Context, p *auth.Principal, id *uuid.UUID, in QuestionInput, m audit.Meta) (Question, error) {
	if errs := checkQuestion(&in); len(errs) > 0 {
		return Question{}, apperr.Validation(errs)
	}
	var out Question
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		var before *Question
		qid := newID()
		if id != nil {
			rows, err := q.QbByIDs(ctx, sqlc.QbByIDsParams{TenantID: p.TenantID, Ids: []uuid.UUID{*id}})
			if err != nil {
				return err
			}
			if len(rows) == 0 {
				return errQuestion
			}
			b := questionOf(questionRow(rows[0]))
			before, qid = &b, *id
		} else {
			n, err := q.QbCount(ctx, p.TenantID)
			if err != nil {
				return err
			}
			if n >= maxQuestions {
				return errTooManyQuestions
			}
		}
		if err := s.questionRefs(ctx, q, p, in.SubjectID, in.ClassLevelID); err != nil {
			return err
		}
		if in.Status == QActive {
			dup, err := q.QbDuplicate(ctx, sqlc.QbDuplicateParams{TenantID: p.TenantID, SubjectID: in.SubjectID, Body: in.Body, ID: qid})
			if err != nil {
				return err
			}
			if dup {
				return apperr.Validation([]apperr.FieldError{fe("body", "duplicate", "This subject already has this question.")})
			}
		}
		opts, _ := json.Marshal(in.Options)
		if err := q.QbUpsert(ctx, sqlc.QbUpsertParams{ID: qid, TenantID: p.TenantID, SubjectID: in.SubjectID,
			ClassLevelID: in.ClassLevelID, Chapter: in.Chapter, Topic: in.Topic, Type: in.Type, Difficulty: in.Difficulty,
			MarksX100: int64(in.Marks), Body: in.Body, Options: opts, Answer: in.Answer, Status: in.Status,
			UserID: &p.UserID}); err != nil {
			return err
		}
		rows, err := q.QbByIDs(ctx, sqlc.QbByIDsParams{TenantID: p.TenantID, Ids: []uuid.UUID{qid}})
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			return errQuestion
		}
		out = questionOf(questionRow(rows[0]))
		action := "exams.questions.create"
		if before != nil {
			action = "exams.questions.update"
		}
		return s.audit(ctx, tx, p, action, "question", qid, nil, before, out, m)
	})
	return out, err
}

func (s *Service) questionRefs(ctx context.Context, q *sqlc.Queries, p *auth.Principal, subjectID uuid.UUID, levelID *uuid.UUID) error {
	ok, err := q.QbSubjectValid(ctx, sqlc.QbSubjectValidParams{TenantID: p.TenantID, ID: subjectID})
	if err != nil {
		return err
	}
	if !ok {
		return apperr.Validation([]apperr.FieldError{fe("subject_id", "exists", "The subject wasn't found.")})
	}
	if levelID != nil {
		ok, err := q.QbLevelValid(ctx, sqlc.QbLevelValidParams{TenantID: p.TenantID, ID: *levelID})
		if err != nil {
			return err
		}
		if !ok {
			return apperr.Validation([]apperr.FieldError{fe("class_level_id", "exists", "The class level wasn't found.")})
		}
	}
	return nil
}

// DeleteOutcome says whether a question was deleted or, because a paper uses it, archived.
type DeleteOutcome struct {
	Outcome string `json:"outcome"` // deleted | archived
}

// DeleteQuestion deletes a question no paper uses; one that a paper uses is archived instead so the paper still prints.
func (s *Service) DeleteQuestion(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) (DeleteOutcome, error) {
	var out DeleteOutcome
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.QbByIDs(ctx, sqlc.QbByIDsParams{TenantID: p.TenantID, Ids: []uuid.UUID{id}})
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			return errQuestion
		}
		before := questionOf(questionRow(rows[0]))
		used, err := q.QbUsed(ctx, sqlc.QbUsedParams{TenantID: p.TenantID, ID: id})
		if err != nil {
			return err
		}
		if used {
			if _, err := q.QbArchive(ctx, sqlc.QbArchiveParams{TenantID: p.TenantID, ID: id, UserID: &p.UserID}); err != nil {
				return err
			}
			out.Outcome = "archived"
			return s.audit(ctx, tx, p, "exams.questions.archive", "question", id, nil, before, nil, m)
		}
		if _, err := q.QbDelete(ctx, sqlc.QbDeleteParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		out.Outcome = "deleted"
		return s.audit(ctx, tx, p, "exams.questions.delete", "question", id, nil, before, nil, m)
	})
	return out, err
}

// ── Blueprints and generation ────────────────────────────────────────────

// QPaperRule picks Count questions of a type (and optionally a difficulty and chapter) into a section.
type QPaperRule struct {
	Type       string `json:"type"`       // '' = any
	Difficulty string `json:"difficulty"` // '' = any
	Chapter    string `json:"chapter"`    // '' = any
	Count      int    `json:"count"`
}

// BlueprintSection is a section of a paper and the rules that fill it.
type BlueprintSection struct {
	Title        string       `json:"title"`
	Instructions string       `json:"instructions"`
	Rules        []QPaperRule `json:"rules"`
}

// GenerateInput is the body of POST /exams/question-papers/generate.
type GenerateInput struct {
	SubjectID    uuid.UUID          `json:"subject_id"`
	ClassLevelID *uuid.UUID         `json:"class_level_id"`
	Seed         *int64             `json:"seed"` // repeat a draw; nil = a new one
	Sections     []BlueprintSection `json:"sections"`
}

// Shortfall is a rule the bank couldn't fill.
type Shortfall struct {
	Section int    `json:"section"` // 0-based
	Rule    int    `json:"rule"`    // 0-based
	Label   string `json:"label"`
	Wanted  int    `json:"wanted"`
	Found   int    `json:"found"`
}

// QPaperSectionFull is a section with its questions.
type QPaperSectionFull struct {
	Title        string     `json:"title"`
	Instructions string     `json:"instructions"`
	Marks        Score      `json:"marks"`
	Questions    []Question `json:"questions"`
}

// Generated is a paper drawn from the bank but not yet saved.
type Generated struct {
	Seed       int64               `json:"seed"`
	Sections   []QPaperSectionFull `json:"sections"`
	TotalMarks Score               `json:"total_marks"`
	Shortfalls []Shortfall         `json:"shortfalls"`
}

func ruleLabel(r QPaperRule) string {
	var parts []string
	if r.Difficulty != "" {
		parts = append(parts, r.Difficulty)
	}
	if r.Type != "" {
		parts = append(parts, strings.ReplaceAll(r.Type, "_", " "))
	} else {
		parts = append(parts, "any type")
	}
	if r.Chapter != "" {
		parts = append(parts, "from "+r.Chapter)
	}
	return fmt.Sprintf("%d × %s", r.Count, strings.Join(parts, " "))
}

// checkBlueprint trims and validates blueprint sections; required says at least one section with rules is needed.
func checkBlueprint(field string, secs []BlueprintSection, required bool) []apperr.FieldError {
	var errs []apperr.FieldError
	if len(secs) > maxPaperSections || (required && len(secs) == 0) {
		return append(errs, fe(field, "count", "Use between 1 and 10 sections."))
	}
	total := 0
	for i := range secs {
		sec := &secs[i]
		sec.Title = strings.TrimSpace(sec.Title)
		sec.Instructions = strings.TrimSpace(sec.Instructions)
		f := fmt.Sprintf("%s[%d]", field, i)
		if sec.Title == "" || len([]rune(sec.Title)) > maxChapterLen {
			errs = append(errs, fe(f+".title", "invalid", "Give each section a title of up to 80 characters."))
		}
		if len([]rune(sec.Instructions)) > maxSectionNote {
			errs = append(errs, fe(f+".instructions", "too_long", "Keep section instructions under 300 characters."))
		}
		if len(sec.Rules) == 0 || len(sec.Rules) > maxRulesPerSection {
			errs = append(errs, fe(f+".rules", "count", "Give each section between 1 and 10 rules."))
		}
		for j := range sec.Rules {
			r := &sec.Rules[j]
			rf := fmt.Sprintf("%s.rules[%d]", f, j)
			r.Chapter = strings.TrimSpace(r.Chapter)
			if r.Type != "" && !slices.Contains(questionTypes, r.Type) {
				errs = append(errs, fe(rf+".type", "invalid", "Unknown question type."))
			}
			if r.Difficulty != "" && !slices.Contains(difficulties, r.Difficulty) {
				errs = append(errs, fe(rf+".difficulty", "invalid", "Difficulty is easy, medium or hard."))
			}
			if len([]rune(r.Chapter)) > maxChapterLen {
				errs = append(errs, fe(rf+".chapter", "too_long", "Keep the chapter under 80 characters."))
			}
			if r.Count < 1 || r.Count > maxRuleCount {
				errs = append(errs, fe(rf+".count", "range", "Pick between 1 and 100 questions per rule."))
			}
			total += r.Count
		}
	}
	if total > maxPaperQuestions {
		errs = append(errs, fe(field, "too_many", "A paper holds up to 200 questions."))
	}
	return errs
}

func (r QPaperRule) matches(q Question) bool {
	return (r.Type == "" || q.Type == r.Type) && (r.Difficulty == "" || q.Difficulty == r.Difficulty) &&
		(r.Chapter == "" || strings.EqualFold(q.Chapter, r.Chapter))
}

func (r QPaperRule) specificity() int {
	n := 0
	for _, v := range []string{r.Type, r.Difficulty, r.Chapter} {
		if v != "" {
			n++
		}
	}
	return n
}

// PickQuestions fills a blueprint from a pool of questions. The draw is shuffled by seed and then prefers the
// questions used in the fewest papers; narrower rules pick first so a broad rule doesn't take what they need.
// No question appears twice. Rules the pool can't fill are reported as shortfalls.
func PickQuestions(pool []Question, secs []BlueprintSection, seed int64) ([]QPaperSectionFull, []Shortfall) {
	rng := rand.New(rand.NewPCG(uint64(seed), 0x9e3779b97f4a7c15)) //nolint:gosec // a repeatable draw, not a secret
	order := slices.Clone(pool)
	rng.Shuffle(len(order), func(i, j int) { order[i], order[j] = order[j], order[i] })
	slices.SortStableFunc(order, func(a, b Question) int { return cmp.Compare(a.UsedIn, b.UsedIn) })

	type ref struct{ sec, rule int }
	var refs []ref
	for i, sec := range secs {
		for j := range sec.Rules {
			refs = append(refs, ref{i, j})
		}
	}
	slices.SortStableFunc(refs, func(a, b ref) int {
		return cmp.Compare(secs[b.sec].Rules[b.rule].specificity(), secs[a.sec].Rules[a.rule].specificity())
	})
	picked := make(map[ref][]Question, len(refs))
	taken := map[uuid.UUID]bool{}
	for _, rf := range refs {
		rule := secs[rf.sec].Rules[rf.rule]
		for _, q := range order {
			if len(picked[rf]) == rule.Count {
				break
			}
			if !taken[q.ID] && rule.matches(q) {
				taken[q.ID] = true
				picked[rf] = append(picked[rf], q)
			}
		}
	}
	out := make([]QPaperSectionFull, len(secs))
	shorts := []Shortfall{}
	for i, sec := range secs {
		out[i] = QPaperSectionFull{Title: sec.Title, Instructions: sec.Instructions, Questions: []Question{}}
		for j, rule := range sec.Rules {
			got := picked[ref{i, j}]
			out[i].Questions = append(out[i].Questions, got...)
			if len(got) < rule.Count {
				shorts = append(shorts, Shortfall{Section: i, Rule: j, Label: ruleLabel(rule), Wanted: rule.Count, Found: len(got)})
			}
		}
		for _, q := range out[i].Questions {
			out[i].Marks += q.Marks
		}
	}
	return out, shorts
}

// Generate draws a paper from the bank by blueprint. Nothing is saved.
func (s *Service) Generate(ctx context.Context, p *auth.Principal, in GenerateInput) (Generated, error) {
	var errs []apperr.FieldError
	if in.SubjectID == uuid.Nil {
		errs = append(errs, fe("subject_id", "required", "Choose the subject."))
	}
	errs = append(errs, checkBlueprint("sections", in.Sections, true)...)
	if len(errs) > 0 {
		return Generated{}, apperr.Validation(errs)
	}
	seed := s.clock.Now().UnixNano() & 0x7fffffffffff
	if in.Seed != nil {
		seed = *in.Seed
	}
	out := Generated{Seed: seed}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		if err := s.questionRefs(ctx, q, p, in.SubjectID, in.ClassLevelID); err != nil {
			return err
		}
		rows, err := q.QbList(ctx, sqlc.QbListParams{TenantID: p.TenantID, SubjectID: &in.SubjectID,
			ClassLevelID: in.ClassLevelID, Status: QActive, Lim: maxGeneratorPool})
		if err != nil {
			return err
		}
		pool := make([]Question, 0, len(rows))
		for _, r := range rows {
			pool = append(pool, questionOf(questionRow(r)))
		}
		out.Sections, out.Shortfalls = PickQuestions(pool, in.Sections, seed)
		for _, sec := range out.Sections {
			out.TotalMarks += sec.Marks
		}
		return nil
	})
	return out, err
}

// ── Papers ────────────────────────────────────────────────────────────────

// QPaperSection is a saved section: its questions by id, in order.
type QPaperSection struct {
	Title        string      `json:"title"`
	Instructions string      `json:"instructions"`
	QuestionIDs  []uuid.UUID `json:"question_ids"`
}

// QPaperInput is the body of POST/PUT /exams/question-papers.
type QPaperInput struct {
	Name            string             `json:"name"`
	SubjectID       uuid.UUID          `json:"subject_id"`
	ClassLevelID    *uuid.UUID         `json:"class_level_id"`
	DurationMinutes int                `json:"duration_minutes"`
	Instructions    string             `json:"instructions"`
	Sections        []QPaperSection    `json:"sections"`
	Blueprint       []BlueprintSection `json:"blueprint"`
	Status          string             `json:"status"` // draft | final; '' = draft
}

// QPaperSummary is a row of the papers list.
type QPaperSummary struct {
	ID              uuid.UUID  `json:"id"`
	Name            string     `json:"name"`
	SubjectID       uuid.UUID  `json:"subject_id"`
	SubjectName     string     `json:"subject_name"`
	ClassLevelID    *uuid.UUID `json:"class_level_id"`
	ClassLevelName  string     `json:"class_level_name"`
	DurationMinutes int        `json:"duration_minutes"`
	TotalMarks      Score      `json:"total_marks"`
	Questions       int        `json:"questions"`
	Status          string     `json:"status"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

// QPaperDetail is a paper with its questions, for editing and printing.
type QPaperDetail struct {
	ID              uuid.UUID           `json:"id"`
	Name            string              `json:"name"`
	SubjectID       uuid.UUID           `json:"subject_id"`
	SubjectName     string              `json:"subject_name"`
	ClassLevelID    *uuid.UUID          `json:"class_level_id"`
	ClassLevelName  string              `json:"class_level_name"`
	DurationMinutes int                 `json:"duration_minutes"`
	Instructions    string              `json:"instructions"`
	Sections        []QPaperSectionFull `json:"sections"`
	Blueprint       []BlueprintSection  `json:"blueprint"`
	TotalMarks      Score               `json:"total_marks"`
	Status          string              `json:"status"`
	Missing         int                 `json:"missing"` // questions no longer in the bank
	UpdatedAt       time.Time           `json:"updated_at"`
}

func checkQPaper(in *QPaperInput) []apperr.FieldError {
	var errs []apperr.FieldError
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len([]rune(in.Name)) > maxPaperName {
		errs = append(errs, fe("name", "invalid", "Name the paper in up to 120 characters."))
	}
	if in.SubjectID == uuid.Nil {
		errs = append(errs, fe("subject_id", "required", "Choose the subject."))
	}
	if in.DurationMinutes < 0 || in.DurationMinutes > 600 {
		errs = append(errs, fe("duration_minutes", "range", "Duration is between 0 and 600 minutes."))
	}
	in.Instructions = strings.TrimSpace(in.Instructions)
	if len([]rune(in.Instructions)) > maxPaperInstruction {
		errs = append(errs, fe("instructions", "too_long", "Keep the instructions under 1,000 characters."))
	}
	if in.Status == "" {
		in.Status = QPaperDraft
	}
	if in.Status != QPaperDraft && in.Status != QPaperFinal {
		errs = append(errs, fe("status", "invalid", "Status is draft or final."))
	}
	if len(in.Sections) == 0 || len(in.Sections) > maxPaperSections {
		errs = append(errs, fe("sections", "count", "Use between 1 and 10 sections."))
	}
	seen := map[uuid.UUID]bool{}
	total := 0
	for i := range in.Sections {
		sec := &in.Sections[i]
		f := fmt.Sprintf("sections[%d]", i)
		sec.Title = strings.TrimSpace(sec.Title)
		sec.Instructions = strings.TrimSpace(sec.Instructions)
		if sec.Title == "" || len([]rune(sec.Title)) > maxChapterLen {
			errs = append(errs, fe(f+".title", "invalid", "Give each section a title of up to 80 characters."))
		}
		if len([]rune(sec.Instructions)) > maxSectionNote {
			errs = append(errs, fe(f+".instructions", "too_long", "Keep section instructions under 300 characters."))
		}
		if sec.QuestionIDs == nil {
			sec.QuestionIDs = []uuid.UUID{}
		}
		for _, id := range sec.QuestionIDs {
			if seen[id] {
				errs = append(errs, fe(f+".question_ids", "duplicate", "A question appears twice in the paper."))
				break
			}
			seen[id] = true
		}
		total += len(sec.QuestionIDs)
	}
	if total == 0 && len(in.Sections) > 0 {
		errs = append(errs, fe("sections", "empty", "Add at least one question."))
	}
	if total > maxPaperQuestions {
		errs = append(errs, fe("sections", "too_many", "A paper holds up to 200 questions."))
	}
	if in.Blueprint == nil {
		in.Blueprint = []BlueprintSection{}
	}
	errs = append(errs, checkBlueprint("blueprint", in.Blueprint, false)...)
	return errs
}

// Papers lists question papers, newest first.
func (s *Service) Papers(ctx context.Context, p *auth.Principal, subjectID *uuid.UUID) ([]QPaperSummary, error) {
	out := []QPaperSummary{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.QpList(ctx, sqlc.QpListParams{TenantID: p.TenantID, SubjectID: subjectID})
		for _, r := range rows {
			out = append(out, QPaperSummary{ID: r.ID, Name: r.Name, SubjectID: r.SubjectID, SubjectName: r.SubjectName,
				ClassLevelID: r.ClassLevelID, ClassLevelName: r.ClassLevelName, DurationMinutes: int(r.DurationMinutes),
				TotalMarks: Score(r.TotalX100), Questions: int(r.Questions), Status: r.Status, UpdatedAt: r.UpdatedAt})
		}
		return err
	})
	return out, err
}

// Paper returns a paper with its questions. A final paper shows the questions as they were when it was made final.
func (s *Service) Paper(ctx context.Context, p *auth.Principal, id uuid.UUID) (QPaperDetail, error) {
	var out QPaperDetail
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		var err error
		out, err = s.paper(ctx, q, p, id)
		return err
	})
	return out, err
}

func (s *Service) paper(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (QPaperDetail, error) {
	r, err := q.QpGet(ctx, sqlc.QpGetParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) {
		return QPaperDetail{}, errQPaper
	}
	if err != nil {
		return QPaperDetail{}, err
	}
	var secs []QPaperSection
	if err := json.Unmarshal(r.Sections, &secs); err != nil {
		return QPaperDetail{}, err
	}
	out := QPaperDetail{ID: r.ID, Name: r.Name, SubjectID: r.SubjectID, SubjectName: r.SubjectName,
		ClassLevelID: r.ClassLevelID, ClassLevelName: r.ClassLevelName, DurationMinutes: int(r.DurationMinutes),
		Instructions: r.Instructions, Blueprint: []BlueprintSection{}, Status: r.Status, UpdatedAt: r.UpdatedAt}
	_ = json.Unmarshal(r.Blueprint, &out.Blueprint)
	if out.Blueprint == nil {
		out.Blueprint = []BlueprintSection{}
	}
	byID := map[uuid.UUID]Question{}
	if len(r.Snapshot) > 0 {
		var snap []Question
		if err := json.Unmarshal(r.Snapshot, &snap); err != nil {
			return QPaperDetail{}, err
		}
		for _, x := range snap {
			byID[x.ID] = x
		}
	} else {
		byID, err = questionsByID(ctx, q, p.TenantID, sectionIDs(secs))
		if err != nil {
			return QPaperDetail{}, err
		}
	}
	out.Sections, out.Missing = fillSections(secs, byID)
	for _, sec := range out.Sections {
		out.TotalMarks += sec.Marks
	}
	return out, nil
}

func sectionIDs(secs []QPaperSection) []uuid.UUID {
	var ids []uuid.UUID
	for _, sec := range secs {
		ids = append(ids, sec.QuestionIDs...)
	}
	return ids
}

func questionsByID(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]Question, error) {
	out := map[uuid.UUID]Question{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := q.QbByIDs(ctx, sqlc.QbByIDsParams{TenantID: tenantID, Ids: ids})
	for _, r := range rows {
		out[r.ID] = questionOf(questionRow(r))
	}
	return out, err
}

// fillSections resolves question ids; ids that are not found are counted as missing.
func fillSections(secs []QPaperSection, byID map[uuid.UUID]Question) ([]QPaperSectionFull, int) {
	out := make([]QPaperSectionFull, 0, len(secs))
	missing := 0
	for _, sec := range secs {
		f := QPaperSectionFull{Title: sec.Title, Instructions: sec.Instructions, Questions: []Question{}}
		for _, id := range sec.QuestionIDs {
			x, ok := byID[id]
			if !ok {
				missing++
				continue
			}
			f.Questions = append(f.Questions, x)
			f.Marks += x.Marks
		}
		out = append(out, f)
	}
	return out, missing
}

// SavePaper creates (id nil) or replaces a paper. Every question must be in the bank and of the paper's subject.
// Making a paper final keeps a copy of its questions; a final paper can only be moved back to draft (with edits).
func (s *Service) SavePaper(ctx context.Context, p *auth.Principal, id *uuid.UUID, in QPaperInput, m audit.Meta) (QPaperDetail, error) {
	if errs := checkQPaper(&in); len(errs) > 0 {
		return QPaperDetail{}, apperr.Validation(errs)
	}
	var out QPaperDetail
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		var before *QPaperDetail
		pid := newID()
		if id != nil {
			b, err := s.paper(ctx, q, p, *id)
			if err != nil {
				return err
			}
			if b.Status == QPaperFinal && in.Status == QPaperFinal {
				return errPaperFinal
			}
			before, pid = &b, *id
		} else {
			n, err := q.QpCount(ctx, p.TenantID)
			if err != nil {
				return err
			}
			if n >= maxPapers {
				return errTooManyPapers
			}
		}
		if err := s.questionRefs(ctx, q, p, in.SubjectID, in.ClassLevelID); err != nil {
			return err
		}
		byID, err := questionsByID(ctx, q, p.TenantID, sectionIDs(in.Sections))
		if err != nil {
			return err
		}
		var total Score
		var snap []Question
		for i, sec := range in.Sections {
			for _, qid := range sec.QuestionIDs {
				x, ok := byID[qid]
				if !ok {
					return apperr.Validation([]apperr.FieldError{fe(fmt.Sprintf("sections[%d].question_ids", i), "exists", "A question wasn't found in the bank.")})
				}
				if x.SubjectID != in.SubjectID {
					return apperr.Validation([]apperr.FieldError{fe(fmt.Sprintf("sections[%d].question_ids", i), "subject", "A question is from another subject.")})
				}
				total += x.Marks
				snap = append(snap, x)
			}
		}
		secs, _ := json.Marshal(in.Sections)
		bp, _ := json.Marshal(in.Blueprint)
		var snapshot []byte
		if in.Status == QPaperFinal {
			snapshot, _ = json.Marshal(snap)
		}
		if err := q.QpUpsert(ctx, sqlc.QpUpsertParams{ID: pid, TenantID: p.TenantID, Name: in.Name, SubjectID: in.SubjectID,
			ClassLevelID: in.ClassLevelID, DurationMinutes: int32(in.DurationMinutes), Instructions: in.Instructions, //nolint:gosec // 0..600
			Sections: secs, Blueprint: bp, TotalX100: int64(total), Status: in.Status, Snapshot: snapshot,
			UserID: &p.UserID}); err != nil {
			return err
		}
		out, err = s.paper(ctx, q, p, pid)
		if err != nil {
			return err
		}
		action := "exams.question_papers.create"
		if before != nil {
			action = "exams.question_papers.update"
		}
		return s.audit(ctx, tx, p, action, "question_paper", pid, nil, qpaperAudit(before), qpaperAudit(&out), m)
	})
	return out, err
}

// qpaperAudit keeps audit rows small: the paper without question bodies.
func qpaperAudit(d *QPaperDetail) any {
	if d == nil {
		return nil
	}
	type sec struct {
		Title     string      `json:"title"`
		Questions []uuid.UUID `json:"question_ids"`
	}
	secs := make([]sec, 0, len(d.Sections))
	for _, s := range d.Sections {
		ids := make([]uuid.UUID, 0, len(s.Questions))
		for _, q := range s.Questions {
			ids = append(ids, q.ID)
		}
		secs = append(secs, sec{s.Title, ids})
	}
	return map[string]any{"name": d.Name, "subject_id": d.SubjectID, "status": d.Status, "total_marks": d.TotalMarks,
		"duration_minutes": d.DurationMinutes, "sections": secs}
}

// DeletePaper deletes a paper.
func (s *Service) DeletePaper(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		b, err := s.paper(ctx, q, p, id)
		if err != nil {
			return err
		}
		if _, err := q.QpDelete(ctx, sqlc.QpDeleteParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "exams.question_papers.delete", "question_paper", id, nil, qpaperAudit(&b), nil, m)
	})
}

// ── Printing ────────────────────────────────────────────────────────────

// QPaperPrint is what the paper template renders.
type QPaperPrint struct {
	School  string
	Paper   QPaperDetail
	Answers bool // print the answer key instead of the paper
}

//go:embed question_paper.html
var questionPaperHTML string

var questionPaperTmpl = template.Must(template.New("paper").Funcs(template.FuncMap{
	"letter": func(i int) string { return string(rune('a' + i)) },
	"lines": func(t string) []int {
		n := 3
		if t == QTypeLong {
			n = 8
		}
		return make([]int, n)
	},
	"num": func(secs []QPaperSectionFull, si, qi int) int {
		n := qi + 1
		for i := 0; i < si; i++ {
			n += len(secs[i].Questions)
		}
		return n
	},
	"correct": func(q Question) string {
		var out []string
		for i, o := range q.Options {
			if o.Correct {
				out = append(out, fmt.Sprintf("(%c) %s", 'a'+i, o.Text))
			}
		}
		return strings.Join(out, "; ")
	},
	"title": func(s string) string {
		if s == "" {
			return s
		}
		return strings.ToUpper(s[:1]) + s[1:]
	},
}).Parse(questionPaperHTML))

// RenderQuestionPaper renders a paper (or its answer key) to HTML.
func RenderQuestionPaper(pp QPaperPrint) ([]byte, error) {
	var b bytes.Buffer
	err := questionPaperTmpl.Execute(&b, pp)
	return b.Bytes(), err
}

// PaperPDF prints a paper or its answer key.
func (s *Service) PaperPDF(ctx context.Context, p *auth.Principal, id uuid.UUID, answers bool) ([]byte, string, error) {
	var pp QPaperPrint
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		d, err := s.paper(ctx, q, p, id)
		if err != nil {
			return err
		}
		school, err := q.QpSchoolName(ctx, p.TenantID)
		pp = QPaperPrint{School: school, Paper: d, Answers: answers}
		return err
	})
	if err != nil {
		return nil, "", err
	}
	html, err := RenderQuestionPaper(pp)
	if err != nil {
		return nil, "", err
	}
	b, err := s.htmlToPDF(ctx, html)
	part := "Question paper"
	if answers {
		part = "Answer key"
	}
	return b, fileName(pp.Paper.Name, part), err
}

// ── Handlers ────────────────────────────────────────────────────────────

func (h *handler) questions(w http.ResponseWriter, r *http.Request) {
	var f QuestionFilter
	for key, dst := range map[string]**uuid.UUID{"subject_id": &f.SubjectID, "class_level_id": &f.ClassLevelID} {
		id, err := optUUID(r, key)
		if err != nil {
			httpx.Error(w, r, err)
			return
		}
		if id != uuid.Nil {
			*dst = &id
		}
	}
	v := r.URL.Query()
	f.Chapter, f.Type, f.Difficulty, f.Status, f.Search = v.Get("chapter"), v.Get("type"), v.Get("difficulty"), v.Get("status"), v.Get("q")
	out, err := h.svc.Questions(r.Context(), auth.MustPrincipal(r.Context()), f)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) chapters(w http.ResponseWriter, r *http.Request) {
	subject, err := queryUUID(r, "subject_id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	level, err := optUUID(r, "class_level_id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var lp *uuid.UUID
	if level != uuid.Nil {
		lp = &level
	}
	out, err := h.svc.Chapters(r.Context(), auth.MustPrincipal(r.Context()), subject, lp)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) saveQuestion(create bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var id *uuid.UUID
		if !create {
			v, err := urlID(r, "id", "Question")
			if err != nil {
				httpx.Error(w, r, err)
				return
			}
			id = &v
		}
		var in QuestionInput
		if !httpx.DecodeAndValidate(w, r, &in) {
			return
		}
		out, err := h.svc.SaveQuestion(r.Context(), auth.MustPrincipal(r.Context()), id, in, audit.MetaFrom(r))
		code := http.StatusOK
		if create {
			code = http.StatusCreated
		}
		reply(w, r, code, out, err)
	}
}

func (h *handler) deleteQuestion(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", "Question")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.DeleteQuestion(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) papers(w http.ResponseWriter, r *http.Request) {
	subject, err := optUUID(r, "subject_id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var sp *uuid.UUID
	if subject != uuid.Nil {
		sp = &subject
	}
	out, err := h.svc.Papers(r.Context(), auth.MustPrincipal(r.Context()), sp)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) generatePaper(w http.ResponseWriter, r *http.Request) {
	var in GenerateInput
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.Generate(r.Context(), auth.MustPrincipal(r.Context()), in)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) paper(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", "Question paper")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.Paper(r.Context(), auth.MustPrincipal(r.Context()), id)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) savePaper(create bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var id *uuid.UUID
		if !create {
			v, err := urlID(r, "id", "Question paper")
			if err != nil {
				httpx.Error(w, r, err)
				return
			}
			id = &v
		}
		var in QPaperInput
		if !httpx.DecodeAndValidate(w, r, &in) {
			return
		}
		out, err := h.svc.SavePaper(r.Context(), auth.MustPrincipal(r.Context()), id, in, audit.MetaFrom(r))
		code := http.StatusOK
		if create {
			code = http.StatusCreated
		}
		reply(w, r, code, out, err)
	}
}

func (h *handler) deletePaper(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", "Question paper")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	noContent(w, r, h.svc.DeletePaper(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r)))
}

func (h *handler) paperPDF(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", "Question paper")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	answers := r.URL.Query().Get("answers") == "true"
	b, name, err := h.svc.PaperPDF(r.Context(), auth.MustPrincipal(r.Context()), id, answers)
	sendPDF(w, r, b, name, err)
}
