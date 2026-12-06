-- One-time setup for a hosted Postgres (Neon, Supabase, …) where you are not a superuser.
-- Run it in the SQL editor of the app database, as the database owner (on Neon: neondb_owner).
-- Replace both passwords first. Then connect as sms_owner and run deploy/grants.sql (before the API first starts).
--
-- sms_owner owns the tables and runs migrations. sms_app is what the API uses at runtime; it is NOT
-- the table owner and has no BYPASSRLS, so Row-Level Security keeps every school's data separate.
CREATE ROLE sms_owner LOGIN PASSWORD 'CHANGE-ME-owner';
CREATE ROLE sms_app   LOGIN PASSWORD 'CHANGE-ME-app';

-- Extensions the migrations use (trusted extensions; created here so sms_owner needs no extra rights).
CREATE EXTENSION IF NOT EXISTS citext;
CREATE EXTENSION IF NOT EXISTS pg_trgm;

GRANT CONNECT ON DATABASE neondb TO sms_owner, sms_app;  -- change "neondb" if your database has another name
GRANT USAGE, CREATE ON SCHEMA public TO sms_owner;
GRANT USAGE ON SCHEMA public TO sms_app;
