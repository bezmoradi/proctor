CREATE TABLE users (id text PRIMARY KEY, email text NOT NULL);
CREATE ROLE writer LOGIN PASSWORD 'drivers-writer';
GRANT SELECT, INSERT ON users TO writer;
