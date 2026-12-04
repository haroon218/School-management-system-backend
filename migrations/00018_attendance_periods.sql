-- +goose Up
-- Per-period attendance (attendance.mode=period). Registers of a lesson carry period_id (+ subject_id). Day-level
-- figures (daily overview, monthly register, student summary, dashboard) read one register per section and date:
-- the daily register if there is one, else the earliest period register of that day.
-- security_invoker keeps the underlying table's RLS in force for the caller.
CREATE VIEW attendance_day_sessions WITH (security_invoker = true) AS
SELECT DISTINCT ON (s.section_id, s.date) s.*
FROM attendance_sessions s
LEFT JOIN periods p ON p.id = s.period_id
ORDER BY s.section_id, s.date, (s.period_id IS NOT NULL), p.start_time;

-- +goose Down
DROP VIEW IF EXISTS attendance_day_sessions;
