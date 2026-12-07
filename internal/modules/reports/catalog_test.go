package reports

import (
	"encoding/json"
	"net/url"
	"regexp"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/rbac"
)

var today = time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)

func fieldCodes(errs []apperr.FieldError) map[string]string {
	out := map[string]string{}
	for _, e := range errs {
		out[e.Field] = e.Code
	}
	return out
}

func testDef() *Definition {
	return &Definition{ID: "t.test", Params: []Param{
		{Key: "period", Label: "Period", Kind: PDateRange, Required: true, MaxDays: 31},
		{Key: "on", Label: "Date", Kind: PDate, Default: "today"},
		{Key: "month", Label: "Month", Kind: PMonth, Default: "last_month"},
		{Key: "mode", Label: "Mode", Kind: PSelect, Options: []Option{{Value: "cash", Label: "Cash"}}},
		{Key: "top", Label: "Top", Kind: PNumber, Min: intp(1), Max: intp(50)},
		{Key: "low", Label: "Low", Kind: PBool},
		{Key: "class_id", Label: "Class", Kind: PClass},
		{Key: "exam_id", Label: "Exam", Kind: PExam, Required: true},
	}}
}

func TestParseDefaults(t *testing.T) {
	id := uuid.New()
	v, errs := testDef().parse(url.Values{"exam_id": {id.String()}}, today, nil)
	require.Empty(t, errs)
	require.Equal(t, map[string]string{"period_from": "2026-12-01", "period_to": "2026-12-07", "on": "2026-12-07",
		"month": "2026-11", "exam_id": id.String()}, v.echo())
}

func TestParseRejects(t *testing.T) {
	q := url.Values{
		"period_from": {"2026-12-10"}, "period_to": {"2026-12-01"}, // reversed
		"on": {"07/12/2026"}, "month": {"2026-13"}, "mode": {"bitcoin"}, "top": {"500"}, "low": {"maybe"},
		"class_id": {"not-a-uuid"}, "sneaky": {"1"},
	}
	_, errs := testDef().parse(q, today, nil)
	require.Equal(t, map[string]string{
		"period_to": "before_start", "on": "invalid_date", "month": "invalid_month", "mode": "invalid_option",
		"top": "out_of_range", "low": "invalid_bool", "class_id": "invalid_id", "exam_id": "required", "sneaky": "unknown_param",
	}, fieldCodes(errs))
}

func TestParseRangeCap(t *testing.T) {
	_, errs := testDef().parse(url.Values{"period_from": {"2026-01-01"}, "period_to": {"2026-12-01"}, "exam_id": {uuid.NewString()}}, today, nil)
	require.Equal(t, map[string]string{"period_to": "range_too_long"}, fieldCodes(errs))
	// Engine keys are not "unknown".
	_, errs = testDef().parse(url.Values{"branch_id": {"x"}, "academic_year_id": {"y"}, "format": {"csv"}, "exam_id": {uuid.NewString()}}, today, nil)
	require.Empty(t, errs)
}

// The catalog is data the web app trusts: ids, keys and types must be consistent.
func TestCatalogIsWellFormed(t *testing.T) {
	idRe := regexp.MustCompile(`^[a-z][a-z_]*\.[a-z][a-z_]*$`)
	types := map[ColumnType]bool{CText: true, CNumber: true, CMoney: true, CPercent: true, CDate: true, CDateTime: true, CBadge: true, CBool: true}
	seen := map[string]bool{}
	for _, d := range catalog {
		require.Regexp(t, idRe, d.ID)
		require.False(t, seen[d.ID], "duplicate id %s", d.ID)
		seen[d.ID] = true
		require.NotEmpty(t, d.Title, d.ID)
		require.NotEmpty(t, d.Category, d.ID)
		require.NotEmpty(t, d.Permissions, d.ID)
		for _, p := range d.Permissions {
			_, known := rbac.Index(p)
			require.True(t, known, "%s: unknown permission %s", d.ID, p)
		}
		if d.Link != "" {
			require.Nil(t, d.run, d.ID)
			continue
		}
		require.NotNil(t, d.run, d.ID)
		require.NotEmpty(t, d.Columns, d.ID)
		keys := map[string]bool{}
		for _, c := range d.Columns {
			require.True(t, types[c.Type], "%s.%s type %q", d.ID, c.Key, c.Type)
			require.False(t, keys[c.Key], "%s: duplicate column %s", d.ID, c.Key)
			keys[c.Key] = true
			if c.Total {
				require.Contains(t, []ColumnType{CNumber, CMoney}, c.Type, "%s.%s total", d.ID, c.Key)
			}
		}
		if d.Chart != nil {
			require.True(t, keys[d.Chart.X], "%s chart x", d.ID)
			for _, y := range d.Chart.Y {
				require.True(t, keys[y], "%s chart y %s", d.ID, y)
			}
		}
		pkeys := map[string]bool{}
		for _, p := range d.Params {
			require.False(t, reserved[p.Key], "%s: reserved key %s", d.ID, p.Key)
			require.False(t, pkeys[p.Key], "%s: duplicate param %s", d.ID, p.Key)
			pkeys[p.Key] = true
			if p.Kind == PSelect {
				require.NotEmpty(t, p.Options, "%s.%s", d.ID, p.Key)
			}
			if p.DependsOn != "" {
				require.True(t, pkeys[p.DependsOn], "%s.%s depends on a later or missing param", d.ID, p.Key)
			}
			// Defaults must be valid values.
			if p.Default != "" {
				_, errs := d.parse(url.Values{}, today, nil)
				for _, e := range errs {
					require.NotEqual(t, p.Key, e.Field, "%s.%s default %q: %s", d.ID, p.Key, p.Default, e.Message)
				}
			}
		}
	}
}

func TestCatalogFiltersByPermission(t *testing.T) {
	s := &Service{}
	none := &auth.Principal{Perms: rbac.NewSet()}
	require.Empty(t, s.Catalog(none))
	fees := &auth.Principal{Perms: rbac.NewSet("fees.report.view")}
	for _, e := range s.Catalog(fees) {
		require.Equal(t, catFees, e.Category, e.ID)
	}
	_, err := definition(none, "fees.outstanding")
	require.Equal(t, apperr.KindForbidden, apperr.As(err).Kind)
	_, err = definition(fees, "nope.nope")
	require.Equal(t, apperr.KindNotFound, apperr.As(err).Kind)
}

func TestTotalsAndCells(t *testing.T) {
	rows, err := toRows([]map[string]any{{"n": 2, "m": 150, "p": 1.5}, {"n": 3, "m": 1, "p": 2.25}})
	require.NoError(t, err)
	got := totals([]Column{{Key: "n", Type: CNumber, Total: true}, {Key: "m", Type: CMoney, Total: true}, {Key: "p", Type: CNumber, Total: true}}, rows)
	require.Equal(t, map[string]any{"n": int64(5), "m": int64(151), "p": 3.75}, got)
	require.Equal(t, "1.51", cell(Column{Type: CMoney}, json.Number("151"), "UTC"))
	require.Equal(t, "-0.05", cell(Column{Type: CMoney}, json.Number("-5"), "UTC"))
	require.Equal(t, "Yes", cell(Column{Type: CBool}, true, "UTC"))
	require.Equal(t, "Bank transfer", cell(Column{Type: CBadge}, "bank_transfer", "UTC"))
	require.Equal(t, "2026-12-07 06:55", cell(Column{Type: CDateTime}, "2026-12-07T01:55:23.38859Z", "Asia/Karachi"))
}
