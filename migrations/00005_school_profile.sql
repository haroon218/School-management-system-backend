-- +goose Up
-- M02 school profile fields (shown on challans, report cards and the portal header).
ALTER TABLE tenants
    ADD COLUMN registration_no text,
    ADD COLUMN affiliation     text,
    ADD COLUMN motto           text,
    ADD COLUMN contact         jsonb NOT NULL DEFAULT '{}'; -- {phone, email, website, address:{line1,line2,city,state,postal_code}}

-- +goose Down
ALTER TABLE tenants DROP COLUMN IF EXISTS registration_no, DROP COLUMN IF EXISTS affiliation,
    DROP COLUMN IF EXISTS motto, DROP COLUMN IF EXISTS contact;
