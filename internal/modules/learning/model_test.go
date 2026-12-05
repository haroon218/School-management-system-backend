package learning

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestRosterStatus(t *testing.T) {
	due := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	graded := SubGraded
	require.Equal(t, SubPending, rosterStatus(nil, due, due))
	require.Equal(t, SubMissing, rosterStatus(nil, due, due.Add(time.Second)))
	require.Equal(t, SubGraded, rosterStatus(&graded, due, due.Add(time.Hour)))

	st, late := submissionState(due, due)
	require.Equal(t, SubSubmitted, st)
	require.False(t, late)
	st, late = submissionState(due, due.Add(time.Minute))
	require.Equal(t, SubLate, st)
	require.True(t, late)
}

func TestCanSubmit(t *testing.T) {
	due := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	after := due.Add(time.Hour)
	graded, returned, submitted := SubGraded, SubReturned, SubSubmitted
	require.NoError(t, canSubmit(nil, due, false, due))
	require.NoError(t, canSubmit(&submitted, due, false, due), "replace before the due time")
	require.True(t, errors.Is(canSubmit(nil, due, false, after), errClosed))
	require.NoError(t, canSubmit(nil, due, true, after), "late work allowed")
	require.NoError(t, canSubmit(&returned, due, false, after), "returned work can come back")
	require.True(t, errors.Is(canSubmit(&graded, due, true, due), errGraded))
}

func TestCheckMarks(t *testing.T) {
	ten := int16(10)
	n := func(v int) *int { return &v }
	require.NoError(t, checkMarks(nil, nil))
	require.Error(t, checkMarks(n(3), nil))
	require.Error(t, checkMarks(nil, &ten))
	require.NoError(t, checkMarks(n(0), &ten))
	require.NoError(t, checkMarks(n(10), &ten))
	require.Error(t, checkMarks(n(11), &ten))
}

func TestParseIDs(t *testing.T) {
	a := uuid.New()
	ids, err := parseIDs("attachments", []string{a.String(), a.String()})
	require.NoError(t, err)
	require.Equal(t, []uuid.UUID{a}, ids)
	_, err = parseIDs("attachments", []string{"nope"})
	require.Error(t, err)
}
