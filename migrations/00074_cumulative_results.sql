-- +goose Up
-- E10 cumulative results (D103): a combined result is a term result, a year (final) result or other. Year GPA and
-- CGPA are worked out from published term/year results; transcripts print them.
ALTER TABLE result_aggregations ADD COLUMN kind text NOT NULL DEFAULT 'other' CHECK (kind IN ('term', 'year', 'other'));

-- +goose Down
ALTER TABLE result_aggregations DROP COLUMN IF EXISTS kind;
