-- +goose Up
-- 5.9 Platform announcements (M00, D085): notices from Campus OS to the staff of every school (maintenance,
-- new features, billing changes). Global tables: they belong to the platform, not to a school.

CREATE TABLE platform_announcements (
    id          uuid PRIMARY KEY,
    title       text NOT NULL CHECK (length(title) BETWEEN 1 AND 120),
    body        text NOT NULL CHECK (length(body) BETWEEN 1 AND 2000),
    tone        text NOT NULL CHECK (tone IN ('info', 'warning', 'critical')),
    audience    text NOT NULL CHECK (audience IN ('staff', 'admins')),
    starts_at   timestamptz NOT NULL,
    ends_at     timestamptz CHECK (ends_at IS NULL OR ends_at > starts_at),
    created_by  uuid REFERENCES users(id),
    archived_at timestamptz,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ix_platform_announcements__live ON platform_announcements (starts_at) WHERE archived_at IS NULL;
SELECT setup_global_table('platform_announcements');

CREATE TABLE platform_announcement_dismissals (
    announcement_id uuid NOT NULL REFERENCES platform_announcements(id) ON DELETE CASCADE,
    user_id         uuid NOT NULL REFERENCES users(id),
    created_at      timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (announcement_id, user_id)
);

-- +goose Down
DROP TABLE IF EXISTS platform_announcement_dismissals;
DROP TABLE IF EXISTS platform_announcements;
