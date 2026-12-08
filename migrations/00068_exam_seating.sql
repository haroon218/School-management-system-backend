-- +goose Up
-- E3 (D096): exam sessions, date sheet publishing, seating plans and their rooms.

ALTER TABLE exams
    ADD COLUMN sessions               jsonb,        -- [{"name":"Morning","start":"09:00","end":"12:00"}]
    ADD COLUMN date_sheet_published_at timestamptz, -- set when the exam is first scheduled; families were told
    ADD COLUMN seating                jsonb;        -- generator options {"mix":true,"gap":false,"order":"roll"}

-- The rooms an exam seats students in, with their grid.
CREATE TABLE exam_seating_rooms (
    id         uuid PRIMARY KEY,
    tenant_id  uuid NOT NULL REFERENCES tenants(id),
    exam_id    uuid NOT NULL REFERENCES exams(id) ON DELETE CASCADE,
    room_id    uuid NOT NULL REFERENCES rooms(id),
    rows       int  NOT NULL CHECK (rows BETWEEN 1 AND 50),
    cols       int  NOT NULL CHECK (cols BETWEEN 1 AND 30),
    position   int  NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_exam_seating_rooms__exam_room UNIQUE (exam_id, room_id)
);
CREATE INDEX ix_exam_seating_rooms__tenant_exam ON exam_seating_rooms (tenant_id, exam_id);
CREATE INDEX ix_exam_seating_rooms__room ON exam_seating_rooms (room_id);
SELECT setup_tenant_table('exam_seating_rooms');

-- One seat per student for the whole exam.
CREATE TABLE exam_seats (
    id              uuid PRIMARY KEY,
    tenant_id       uuid NOT NULL REFERENCES tenants(id),
    exam_id         uuid NOT NULL REFERENCES exams(id) ON DELETE CASCADE,
    seating_room_id uuid NOT NULL REFERENCES exam_seating_rooms(id) ON DELETE CASCADE,
    enrollment_id   uuid NOT NULL REFERENCES enrollments(id),
    seat_no         int  NOT NULL CHECK (seat_no > 0),
    row_no          int  NOT NULL CHECK (row_no > 0),
    col_no          int  NOT NULL CHECK (col_no > 0),
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_exam_seats__exam_enrollment UNIQUE (exam_id, enrollment_id),
    CONSTRAINT ux_exam_seats__room_seat UNIQUE (seating_room_id, seat_no)
);
CREATE INDEX ix_exam_seats__tenant_exam ON exam_seats (tenant_id, exam_id);
CREATE INDEX ix_exam_seats__enrollment ON exam_seats (enrollment_id);
SELECT setup_tenant_table('exam_seats');

-- +goose Down
DROP TABLE IF EXISTS exam_seats;
DROP TABLE IF EXISTS exam_seating_rooms;
ALTER TABLE exams DROP COLUMN IF EXISTS sessions, DROP COLUMN IF EXISTS date_sheet_published_at,
    DROP COLUMN IF EXISTS seating;
