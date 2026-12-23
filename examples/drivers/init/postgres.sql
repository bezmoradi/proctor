CREATE TABLE users (id text PRIMARY KEY, email text NOT NULL);
CREATE ROLE writer LOGIN PASSWORD 'drivers-writer';
GRANT SELECT, INSERT ON users TO writer;
CREATE ROLE filtered LOGIN PASSWORD 'drivers-filtered';
CREATE DATABASE filtered;
CREATE ROLE functions LOGIN PASSWORD 'drivers-functions';
CREATE DATABASE functions;
\c filtered
CREATE TABLE users (id text PRIMARY KEY, email text NOT NULL);
ALTER TABLE users ENABLE ROW LEVEL SECURITY;
CREATE POLICY own_rows ON users USING (id = current_user);
GRANT SELECT ON users TO filtered;
\c functions
CREATE TABLE users (id text PRIMARY KEY, email text NOT NULL);
GRANT SELECT ON users TO functions;
CREATE FUNCTION user_count() RETURNS bigint LANGUAGE sql SECURITY DEFINER AS 'SELECT count(*) FROM users';
