-- +goose Up
-- P6 (D110): payslips out. Payslips remember when they were last emailed; what a payslip shows (YTD, leave balance,
-- attendance) and whether locking a run emails payslips live in settings under payroll.payslip_options.
ALTER TABLE payslips
    ADD COLUMN emailed_at  timestamptz,
    ADD COLUMN email_count smallint NOT NULL DEFAULT 0 CHECK (email_count >= 0);

-- +goose Down
ALTER TABLE payslips DROP COLUMN IF EXISTS email_count, DROP COLUMN IF EXISTS emailed_at;
