-- TEST ONLY. Bootstraps the postgres-test-restricted service, whose well-known
-- password is published in this repository. The migrations name the owner `chat`,
-- and a bootstrap superuser cannot lose SUPERUSER, so this cluster is bootstrapped by
-- another role and makes `chat` what production should run: not a superuser, and
-- subject to row security.
CREATE ROLE chat LOGIN PASSWORD 'chat' NOSUPERUSER NOBYPASSRLS NOCREATEDB NOCREATEROLE;
ALTER DATABASE chat OWNER TO chat;
