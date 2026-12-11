CREATE KEYSPACE IF NOT EXISTS shop WITH replication = {'class': 'NetworkTopologyStrategy', 'dc1': 1};
CREATE TABLE IF NOT EXISTS shop.users (id text PRIMARY KEY, email text, tags list<text>, balance decimal, seen timestamp);
CREATE ROLE IF NOT EXISTS reader WITH LOGIN = true AND PASSWORD = 'drivers-reader';
GRANT SELECT ON TABLE shop.users TO reader;
CREATE ROLE IF NOT EXISTS writer WITH LOGIN = true AND PASSWORD = 'drivers-writer';
GRANT SELECT ON TABLE shop.users TO writer;
GRANT MODIFY ON TABLE shop.users TO writer;
