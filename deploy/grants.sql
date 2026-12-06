-- Grants the runtime role (sms_app) what it needs in the CURRENT database.
-- Run it connected to the app database as the owner role (sms_owner) or a superuser.
-- Safe to run again; covers tables that already exist and ones created later by migrations.
SET client_min_messages = error;
GRANT USAGE ON SCHEMA public TO sms_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO sms_app;
GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO sms_app;
GRANT EXECUTE ON ALL FUNCTIONS IN SCHEMA public TO sms_app;
ALTER DEFAULT PRIVILEGES FOR ROLE sms_owner IN SCHEMA public GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO sms_app;
ALTER DEFAULT PRIVILEGES FOR ROLE sms_owner IN SCHEMA public GRANT USAGE, SELECT ON SEQUENCES TO sms_app;
ALTER DEFAULT PRIVILEGES FOR ROLE sms_owner IN SCHEMA public GRANT EXECUTE ON FUNCTIONS TO sms_app;
