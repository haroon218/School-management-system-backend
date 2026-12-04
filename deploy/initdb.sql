-- Creates the two DB roles. Run once as superuser (docker-compose mounts this automatically).
-- sms_owner: owns tables, runs migrations (RLS does not apply to owners).
-- sms_app:   used by the API at runtime; NOT the owner, so Row-Level Security is enforced.
CREATE ROLE sms_owner LOGIN PASSWORD 'sms_owner';
CREATE ROLE sms_app   LOGIN PASSWORD 'sms_app';
CREATE DATABASE sms OWNER sms_owner;
\connect sms
GRANT USAGE ON SCHEMA public TO sms_app;
ALTER DEFAULT PRIVILEGES FOR ROLE sms_owner IN SCHEMA public
    GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO sms_app;
ALTER DEFAULT PRIVILEGES FOR ROLE sms_owner IN SCHEMA public
    GRANT USAGE, SELECT ON SEQUENCES TO sms_app;
ALTER DEFAULT PRIVILEGES FOR ROLE sms_owner IN SCHEMA public
    GRANT EXECUTE ON FUNCTIONS TO sms_app;
