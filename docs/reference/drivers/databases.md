# Database drivers

The drivers that read what an application stores: `postgres`, `mysql`, `sqlite`, `mongodb`, `cassandra` and `redis`, each with a user or role that can only read.

A read is only as current as the server the binding names. Name the primary: a PostgreSQL, MySQL, MariaDB or Redis replica can lack a write the primary acknowledged, and Proctor doesn't check for it. MongoDB finds its primary by itself, and Cassandra's section says which [consistency](#cassandra-checks) its reads use. When the server closed a connection between two queries, such as after a restart, the PostgreSQL and MySQL drivers connect again before the next one.

A query's `args`, and a MongoDB `filter`, take `${run.id}`, a saved value, an identity's value such as `${alice.id}` and the other [references](../specifications.md#references-and-tables), but no `${secret.<name>}` or `${fill(N)}` (HTTP-02).

## PostgreSQL checks

- `postgres.query`: `connection`, `query`, `args`; fact `row_count`, `rows`. Policy `connections: { <name>: { schemas, objects, timeout } }`, each connection used by a step and with `objects` required (DB-07) and names lower-case and unquoted, and `timeout` (default 5s, at most 1m; DB-08 refuses another) the most a query call on the connection takes, connecting included; binding `<name>_dsn_env`. Sessions run with `application_name=proctor` and `default_transaction_read_only=on`; connecting times out after 5 s; `timeout` is the deadline of a step without a `timeout` of its own, and validation refuses a step `timeout` longer than it (exit 3, TIME-13), since the driver cancels the statement 250 ms before the deadline anyway; values read as [PostgreSQL values](#postgresql-values) says; the role check also refuses `MAINTAIN` on PostgreSQL 17 and later.

A database check runs one parameterized, read-only query. `query` is one statement starting with `SELECT`, `WITH`, `TABLE` or `VALUES`, possibly after `(`; validation refuses another, a second statement after `;`, an `INSERT`, `UPDATE`, `DELETE`, `MERGE` or `INTO` anywhere in it, a locking clause such as `FOR UPDATE` or `FOR SHARE`, and a string, quoted name or comment that never ends (exit 3, DB-09). It reads strings, `$$` strings, quoted names and comments as PostgreSQL does, so a word inside one doesn't count; a column named `update` is written `"update"`. The read-only session and the role check below still stop anything this misses. More than 10,000 rows is ERROR `unsupported_result`, and values that come to more than 12 MiB are ERROR `response_too_large`: select fewer columns or rows, or `left(column, 100)` or `length(column)` of a long value. A query reports a target for each declared object it names, `<connection>/<object>` with the object as the policy writes it, so it counts as an act's state check only through a relation that names that object or the whole connection (see [Database targets](#database-targets)).

An unqualified object, such as `runs`, is looked up in the connection's `schemas`, which become the session's `search_path`, so a connection that lists unqualified objects lists their schemas too, such as `schemas: [public]` (DB-03 refuses one with no `schemas`).

Before using the verification role, Proctor checks that the role can only read the objects `proctor.yaml` declares, holds nothing else and owns no object at all, types, domains, large objects, extensions and the other catalog objects included (DB-04), and reports it as `proof read_only`, one for each connection, whose detail names the connection. A declared unqualified object that isn't in `schemas` but exists in another schema fails it with one message naming where it is, such as `declared object runs isn't in the connection's schemas (work) … it exists as public.runs`, rather than as a missing object beside an undeclared one.

- It may not `CREATE` in the database or a schema, use or read a sequence, or read or write a large object. Nor may it run a `SECURITY DEFINER` function outside the system schemas, which reads and writes with its owner's rights: PostgreSQL lets every role run a new function, so run `REVOKE EXECUTE ON FUNCTION <name> FROM PUBLIC` for each one the message names. A trigger function doesn't count, since only a trigger can run it.
- Row-level security may not hide rows from it, since a query would then miss rows that are there and an absence claim would pass (feature `db04.row_security`). A declared table with row-level security needs a permissive policy for the role, for `SELECT` or for all commands, whose expression is `true`, and no restrictive policy that narrows it: `CREATE POLICY proctor_reads_all ON orders FOR SELECT TO proctor_reader USING (true)`. A declared view is followed to the tables it reads, which PostgreSQL filters for the view's owner, or for the role when the view sets `security_invoker`. Proctor doesn't look inside a function a view calls, a foreign table's own server, or the view's own conditions.

### PostgreSQL values

A value reads as JSON, the same with or without `args` (feature `postgres.arrays` for arrays):

| Column type | In the fact |
|---|---|
| `smallint`, `integer`, `bigint`, `oid`, `real`, `double precision`, `numeric` | A number, a `numeric` with its scale; `NaN`, `Infinity` and `-Infinity` read as text |
| `boolean` | `true` or `false` |
| `json`, `jsonb` | The JSON value |
| An array of any type, such as `text[]`, `integer[]`, an enum's array or a two-dimensional `integer[][]` | A list, each element read as its type reads, `NULL` as `null`, a quoted element as its text, and a multidimensional array as lists of lists; the bounds of an array that doesn't start at 1 are dropped |
| `bytea`, or an array of it | Refused, ERROR `unsupported_result`; select `encode(column, 'hex')` instead |
| `NULL` | `null` |
| Any other type, such as `text`, `uuid`, `timestamptz`, `date`, `interval` or an enum | Text as the server writes it |

### Database targets

A postgres, mysql or sqlite query reports `<connection>/<object>` (sqlite `<database>/<object>`) for each object of its connection's `objects` that it names, and a cassandra query `<connection>/<table>` for its table. A relation can then name one table, so a read of `users` doesn't count as the state check of an act that changes `orders`:

```yaml
relations:
  - act: { driver: http, target: /v1/orders }
    shows:
      - { driver: db, target: app/orders }
```

A relation that names the connection, as `{ driver: db, target: app }`, still covers a read of any of its objects, since a read counts when its target lies below a `shows` target. A query names an object when the object's name stands in it as a word or a quoted name, outside strings and comments, compared without regard to case: not right after `AS`, not right before `(`, and, for a declared `schema.name` or `database.table`, not after `.` and another qualifier (in sqlite, not after `.` and anything but `main`). So `SELECT name FROM users WHERE id = $1` reports `app/users`, and a join of `orders` and `users` reports both. The target is what the query names, not proof of what it reads, so a column given the name of a table, as `SELECT 1 orders FROM users`, reports that table too: give columns names of their own. A query that names no declared object reports the connection.

## MySQL checks

- `mysql.query`: `connection`, `query`, `args`; fact `row_count`, `rows`, read as [postgres](#postgresql-checks) reads them. One driver serves MySQL and MariaDB. Policy `connections: { <name>: { objects, timeout } }`, each connection used by a step and with `objects` required (DB-07), each a `table` in the database the DSN names or a `database.table`, unquoted, of letters, digits, `_` and `$`, and `timeout` (default 5s, at most 1m; DB-08 refuses another) the most a query call on the connection takes, connecting included. There is no `schemas`: MySQL has no search path, and the DSN names the database, which may differ by environment or [instance](../../guides/parallel-instances.md). A query's `args` fill its `?` placeholders as a prepared statement's parameters: a whole number goes as an integer, any other number as text. Connecting times out after 5 s; `timeout` is the deadline of a step without a `timeout` of its own, and validation refuses a step `timeout` longer than it (exit 3, TIME-13), since the driver stops the statement 250 ms before the deadline anyway.
- Binding `<name>_dsn_env`, the variable that holds the connection's DSN in the form Go's MySQL driver reads, `user:password@tcp(host:3306)/database` or `user:password@unix(/path/mysqld.sock)/database`, with options such as `?tls=true`; and `<name>_ca_bundle`, the absolute path of a PEM file of at most 1 MiB holding the CA certificates that sign the server's certificate. With `<name>_ca_bundle` the connection uses TLS 1.2 or later and trusts only those certificates; it is refused for a unix socket and beside a `tls` other than `true`. Without it, `tls=true` trusts the system's certificates, and a certificate the driver doesn't trust fails readiness at once, naming `<name>_ca_bundle`. The driver sets `program_name=proctor`, and ignores the DSN's `parseTime`, `loc`, `interpolateParams`, `columnsWithAlias`, `clientFoundRows`, `tinyInt1IsBool`, `connectionAttributes` and `timeout`. MYSQL-01 refuses a DSN that doesn't parse, a URL such as `mysql://…`, a DSN that sets `multiStatements` or `allowAllFiles`, a network other than `tcp` or `unix`, a DSN without a database when an object isn't database-qualified, a bad `<name>_ca_bundle`, a key that names no declared connection, and a connection without a DSN.
- Each session runs `SET SESSION TRANSACTION READ ONLY` and `SET SESSION time_zone = '+00:00'` after it connects, overriding the DSN's variables, and each query runs in a `START TRANSACTION READ ONLY` at READ COMMITTED that is rolled back, under the server's statement limit at the connection's `timeout` or less: `max_execution_time` on MySQL, `max_statement_time` on MariaDB. A query that reaches the limit is ERROR `timeout`, also when the server answers instead of failing, as it does for a `SLEEP()` or `BENCHMARK()` it interrupts (`SLEEP()` gives 1): the driver reads the session's `Max_execution_time_exceeded` (MySQL) or `Max_statement_time_exceeded` (MariaDB) before and after each query, and a query whose count went up, or that took as long as its limit, is ERROR `timeout` whatever it returned. A server without that status, older than MySQL 5.7.8 or MariaDB 10.1, makes each query ERROR `query_error`.
- `query` is one statement starting with `SELECT`, `WITH`, `TABLE` or `VALUES`, possibly after `(`; validation refuses another, such as `SHOW`, `EXPLAIN` or `CALL`, a second statement after `;`, an `INSERT` or `REPLACE` that isn't a call of the string function, an `UPDATE`, `DELETE` or `INTO` anywhere in it, a locking clause (`FOR UPDATE`, `FOR SHARE`, `LOCK IN SHARE MODE`), an executable comment `/*! … */`, whose text the server runs, and a string, quoted name or comment that never ends (exit 3, DB-09). It reads strings, quoted names and `#`, `--` and `/* */` comments as MySQL does, so a word inside one doesn't count. The read-only transaction and the user check below still stop anything this misses, and a table the user can't read is ERROR `query_error` with the server's message.
- More than 10,000 rows is ERROR `unsupported_result`, and values that come to more than 12 MiB are ERROR `response_too_large`: select fewer columns or rows, or `LEFT(column, 100)` or `LENGTH(column)` of a long value. A query reports a target for each declared object it names, as [postgres](#postgresql-checks) does ([Database targets](#database-targets)).

Values read as JSON this way, the same with or without `args`:

| Column type | In the fact |
|---|---|
| `TINYINT` to `BIGINT`, signed or unsigned, and `YEAR` | A number; `BOOLEAN` is `TINYINT(1)` and reads as `0` or `1` |
| `DECIMAL` | A number with the column's digits, such as `12.50` |
| `FLOAT`, `DOUBLE` | A number, a `FLOAT` at single precision, so a stored `1.1` reads as `1.1` |
| `BIT` | A number, the bits read as an unsigned integer |
| `JSON` on MySQL | The JSON value; MariaDB's `JSON` is `LONGTEXT` and reads as text |
| `CHAR`, `VARCHAR`, `TEXT`, `ENUM`, `SET` | Text |
| `DATE`, `DATETIME`, `TIMESTAMP`, `TIME` | Text as the server writes it, such as `2024-01-02 03:04:05.678`, a `TIMESTAMP` in UTC |
| `NULL` | `null` |
| `BINARY`, `VARBINARY`, `BLOB`, `GEOMETRY`, and text that isn't UTF-8 | Refused, ERROR `unsupported_result`; select `HEX(column)` or `TO_BASE64(column)` instead |

Before the first scenario, Proctor checks that the connection's user can only read the objects `proctor.yaml` declares (DB-04), and reports it as `proof read_only`, one for each connection, whose detail names the connection, from `SHOW GRANTS FOR CURRENT_USER()` and, on MariaDB, `SHOW GRANTS FOR PUBLIC`. The user may hold `USAGE` and `SELECT` on a declared table or view, or on some of its columns, and nothing else, so the check refuses:

- any other privilege at any level, such as `INSERT`, `UPDATE`, `DELETE`, `CREATE`, `DROP`, `ALTER`, `EXECUTE`, `FILE`, `PROCESS`, `SUPER` or a dynamic privilege such as `SYSTEM_VARIABLES_ADMIN`, `GRANT OPTION` and `PROXY`;
- `SELECT` on `*.*` or on a whole database, which is wider than the declared objects even when they are all its tables, and `SELECT` on a table `proctor.yaml` doesn't declare;
- a role granted to the user, a role active in the session, and MySQL's `mandatory_roles`, since a role's privileges can change without the user's grants changing;
- a session that runs as another account than it logged in as, through a proxy or an anonymous account;
- any other table or database `information_schema` shows the user, since a grant to the anonymous user `''@'%'`, such as the one older installations make for `test`, applies to every account and `SHOW GRANTS` doesn't list it;
- a declared object that doesn't exist, isn't visible to the user, isn't a table or view, or differs in case on a server whose names are case-sensitive.

A user that passes looks like this:

```sql
CREATE USER 'proctor_reader'@'%' IDENTIFIED BY '<password>';
GRANT SELECT ON app.users TO 'proctor_reader'@'%';
GRANT SELECT ON app.orders TO 'proctor_reader'@'%';
```

## SQLite checks

The `sqlite` driver reads what the application stored in an SQLite database file, such as the row a sign-up wrote, with the same step as a [postgres](#postgresql-checks) check: `sqlite.query` runs one parameterized, read-only query and gives `row_count` and `rows`. It observes and never writes. Its policy names each database by an alias, with the tables and views its checks may read, and the binding gives each alias its file:

```yaml
# proctor/proctor.yaml
drivers:
  db:
    official: sqlite
    policy:
      databases:
        app: { objects: [users, orders], timeout: 10s }
```

```yaml
# the binding
drivers:
  db:
    databases: { app: /tmp/proctor-app/data/app.db }
```

```yaml
- id: stored
  do: db.query
  with:
    database: app
    query: SELECT email, active FROM users WHERE email = ?
    args: ["ada-${run.id}@example.com"]
  expect:
    equal: { $.row_count: 1, "$.rows[0].active": 1 }
```

- `sqlite.query`: `database`, `query`, `args`; fact `row_count`, `rows`. Policy `databases: { <name>: { objects, timeout } }`, with at least one database, each used by a step (SQLITE-01). `objects` is required, each a table or view name, lower-case, unquoted and without a schema (DB-07); SQLite compares names without regard to case. `timeout` (default 5s, at most 1m; DB-08 refuses another) is the most a query call on the database takes, opening the file included, and the deadline of a step without a `timeout` of its own; validation refuses a step `timeout` longer than it (exit 3, TIME-13). A database a step names that the policy doesn't is refused (exit 3, INT-12). `proctor diff` lists a longer `timeout` as `driver_timeout_longer`.
- Binding: `databases: { <name>: <absolute path> }`, a clean absolute path for each database the policy names and no other, such as a file under the instance's folder that `up` writes into the binding ([Instance names and folders](../../guides/environments.md#instance-names-and-folders)), and no `<name>_env` keys. `validate --reuse-instance` and `run` refuse a file inside the repository, compared as written and with links resolved, since the tested commit could plant there the database a step reads (exit 3, SQLITE-01). Proctor gives the driver the repository; a binding that sets `drivers.<name>.repository` exits 3.
- The driver never creates a database. It opens the file read-only (`SQLITE_OPEN_READONLY`, what the URI's `mode=ro` sets) for each call and closes it after, so a step reads the file as it is then, even one the application has replaced, and sets `PRAGMA query_only=ON`, SQLite's defensive mode and `trusted_schema` off before it prepares the query. A file that isn't there keeps the driver not ready, which Proctor waits for, as for an application that creates its database when it starts; at a step it is ERROR `unreachable` (SQLITE-02).
- When the driver becomes ready it resolves the real path of the file's folder once, which the report's `proof read_only` names, and opens the file in that folder without following any symbolic link (`SQLITE_OPEN_NOFOLLOW`). A file that is a symbolic link, isn't a regular file or has more than one hard link (on Unix), and a folder on the way that is no longer the one the driver resolved, is never read: `validate --reuse-instance` and `run` refuse such a file that is already there when the driver starts (exit 3), and one that becomes so later keeps the driver not ready, which stops waiting at once, or makes the step ERROR `query_error` (SQLITE-02).
- The application may hold the file open and write to it while a step reads, in WAL or rollback-journal mode, when both run on one kernel (see [Sharing the file](#sharing-the-file)): a read sees the transactions committed when it starts. In WAL mode the driver uses the `-wal` and `-shm` files beside the database, as every SQLite reader does: SQLite creates them when they aren't there and records its reads in the `-shm` file; the database file itself is never written. A read that waits for a lock, such as while a rollback-journal write commits, waits up to the call's deadline, then is ERROR `timeout`.
- `query` is one statement starting with `SELECT`, `WITH` or `VALUES`; validation refuses another (exit 3, SQLITE-03), and a `${...}` in it (DB-01). Before the statement runs, SQLite's authorizer approves each thing it does: reading a declared table or view, reading the query's own common table expressions, `WITH RECURSIVE` included, calling a function other than `load_extension`, and reading the table-valued functions `json_each`, `json_tree` and `generate_series` (unless the database has a table or view of that name). A CTE may have the name of a table, view or table-valued function the database knows: the query then reads the CTE. A query that reads none of its columns, as `count(*)` does, is refused when that object isn't declared, since SQLite gives the driver the name alone: rename the CTE. Anything else is ERROR `query_error`, naming what the query would do (SQLITE-03): a table or view the policy doesn't declare, `sqlite_schema` unless declared, a `pragma_*` function, the `temp` schema, a write, `PRAGMA`, `ATTACH` or a transaction. So is a query of more than one statement or none. A read through a view reads the view's tables too, so declare each table a view reads beside the view.
- Values go in `args`, written in the query as `?` (in order), `?N` or `$N` (`$1` as in a postgres check), one way in each query. A text binds as TEXT, a whole number as INTEGER, another number as REAL, a boolean as the INTEGER 1 or 0 and `null` as NULL. A query that takes another number of values than `args` gives, leaves one of `$1` to `$N` unused, or names a parameter (`:name`, `@name`) is ERROR `query_error`. `args` may hold `${run.id}` and saved values, not `${secret...}` or `${fill(N)}` (HTTP-02).
- Each value in `rows` reads by what SQLite stored, not by the column's declared type: INTEGER and REAL as numbers (`Infinity` and `-Infinity` as text), TEXT as text, NULL as `null`, and BLOB as its bytes in standard base64, such as `"AAE="` for the bytes 0 and 1. SQLite has no boolean, date or JSON type, so a boolean reads as 1 or 0, a date as the text or number the application wrote, and JSON as text: compare a field with `json_extract` in the query. Text that isn't UTF-8 is ERROR `unsupported_result` (select `hex(column)` instead), and so are more than 10,000 rows and two columns with one name. Values that come to more than 12 MiB, and a text or blob longer than 64 MiB, SQLite's length limit for the driver's connection, are ERROR `response_too_large`, so is a query SQLite runs out of memory for: select fewer rows, or `substr(column, 1, 100)` or `length(column)` of a long value.
- A query is a verification step, refused in setup (FIX-03), and needs an expectation (EXE-03); it saves values only when it expects exactly one row, each from a column of that row (EXE-02). It reports `<database>/<object>` for each declared object it names ([Database targets](#database-targets)), so it counts as an act's state check through a relation that names that object or the whole database (INT-20).

### Sharing the file

SQLite keeps readers and writers apart with file locks, so the application and the driver must run on one kernel. On Linux, an application in a container that writes the file through a bind mount shares the host's kernel, and works. Under Docker Desktop on macOS the container runs in a virtual machine whose locks never reach the host, so a read while the application writes can take the application's journal for one a crashed writer left: SQLite can't roll it back through a read-only connection, and the step is ERROR `query_error` with `attempt to write a readonly database`, naming this cause. There, run the application on the host for local runs. The same error comes after the application stopped in the middle of a write, until its next open of the file rolls the write back.

For an application in a container on Linux:

- bind-mount a folder under the instance's folder, not the file itself, so the `-wal`, `-shm` and `-journal` files beside the database are shared too, and give the binding the database's path in that folder on the host;
- a non-root image writes as its own uid, such as 65532 in a distroless image, which a folder of mode `0700` owned by you refuses: run the container with your uid and gid, as `id -u` and `id -g` print them (Compose `user: "1000:1000"`), or make the folder writable for its uid;
- the driver needs to read the database and, in WAL mode, to read and write the `-shm` file beside it, so the files must be readable by you.

## MongoDB checks

The `mongodb` driver reads what the application stored in MongoDB: `mongodb.find` reads the documents that match a filter, and `mongodb.count` counts them. Both observe: besides connecting and logging in, the driver sends only `find` (with `getMore` and `killCursors` on its own cursor), the `aggregate` of a `$match` and a `$group` that counts, `ping`, `connectionStatus` and `listDatabases`. Its policy declares each connection with its database and the collections steps may read:

```yaml
drivers:
  mongo:
    official: mongodb
    policy:
      connections:
        app: { database: shop, collections: [orders, receipts], timeout: 5s }
```

```yaml
- id: order-stored
  do: mongo.find
  with:
    connection: app
    collection: orders
    filter: { number: "${order_number}", status: paid }
    projection: { number: 1, total: 1, created_at: 1 }
  expect:
    equal:
      $.count: 1
      $.documents[0].total['$numberDecimal']: "19.90"
  save: { order_id: "$.documents[0]._id['$oid']" }
- id: one-receipt
  do: mongo.count
  with: { connection: app, collection: receipts, filter: { order_id: { $oid: "${order_id}" } } }
  expect: { equal: { $.count: 1 } }
```

- `filter`, required, is a MongoDB query in [Extended JSON](https://www.mongodb.com/docs/manual/reference/mongodb-extended-json/): `{}` matches every document, query operators such as `$in`, `$gte`, `$elemMatch` and `$expr` work, and a value of another BSON type is written as `{ $oid: "…" }`, `{ $date: "2026-12-01T09:00:00Z" }`, `{ $numberDecimal: "19.90" }` or `{ $numberLong: "…" }`. Only values take `${...}`, never a key, and a reference may stand for a whole value or inside a string, such as `{ $oid: "${order_id}" }`. `$where`, `$function`, `$accumulator` and `$code`, which run JavaScript on the server, are refused anywhere in `filter` or `projection` (exit 3, MONGO-01), and the filter is checked again once values are inserted.
- The driver gets a filter's keys without their order, and sends them sorted. MongoDB matches an embedded document given as a whole value only when its fields come in the same order, so match its fields with dot notation, as `{ "address.city": Berlin }`, rather than `{ address: { city: Berlin, zip: "10115" } }`.
- `projection` chooses the fields `mongodb.find` returns, as MongoDB takes it. `sort` is a list of one-field entries, each `1` or `-1`, such as `[{ created_at: -1 }, { _id: 1 }]`, since a mapping's keys have no order. `limit` is 1 to 1000. None of the three takes `${...}`.
- `mongodb.find`'s fact is `count`, the documents it returned, and `documents`, each in relaxed Extended JSON: a string, boolean, null, array or embedded document as JSON; a 32- or 64-bit integer or a double as a JSON number, and a 64-bit integer exactly; an ObjectId as `{ "$oid": "665f1c2e9b1e8a3d4c5b6a71" }`; a date from 1970 to 9999 as `{ "$date": "2026-11-30T10:00:00.123Z" }` (UTC, with milliseconds when they aren't zero), and another as `{ "$date": { "$numberLong": "<milliseconds>" } }`; a Decimal128 as `{ "$numberDecimal": "19.90" }`, as stored; binary data, a UUID included, as `{ "$binary": { "base64": "AQID", "subType": "00" } }` (subtype `04` for a UUID); and a double that is `NaN` or infinite as `{ "$numberDouble": "NaN" }`. Claim on such a value through its key in brackets, as `$.documents[0]._id['$oid']`. `mongodb.count`'s fact is `count`.
- Without `limit`, more than 1,000 matching documents is ERROR `unsupported_result`; with it, the step returns at most `limit` documents and `count` says how many. Documents that come to more than 8 MiB as Extended JSON are ERROR `unsupported_result` too: read fewer fields with `projection`.
- A `mongodb.find` step can save values only when it expects exactly one document (`expect.equal[$.count]: 1`), from a field of it, as `$.documents[0].<field>`; a `mongodb.count` step can save only `$.count` (EXE-02).
- Both reads are verification steps, refused in setup (FIX-03), and need an expectation (EXE-03). Each reports its target as `collection/<connection>/<collection>`, for a `relations` entry such as `{ driver: mongo, target: collection/app/orders }`. Every declared collection must be read by a step (MONGO-02).
- A collection that doesn't exist reads as empty, as MongoDB reads it, since the application creates a collection when it first writes to it: check the name, since a misspelled one passes every absence claim.
- `timeout` (default 5s, at most 1m; DB-08 refuses another) is the most a call on the connection takes, connecting included. It is the deadline of a step without a `timeout` of its own, and validation refuses a longer step `timeout` (exit 3, TIME-13). The driver gives the server the time that is left as `maxTimeMS`, ending the query 250 ms before the step's deadline.
- Every read goes to the primary with read concern `local`, so it sees each write the primary acknowledged, whatever write concern the application used. A secondary may lag behind, and read concern `majority` hides a write that isn't on most members yet. A server that isn't a writable primary, such as a secondary named with `directConnection=true`, isn't ready, and the message says so.

The binding gives each connection's URI through the environment, never from YAML:

```yaml
drivers:
  mongo:
    app_uri_env: MONGO_READER_URI
```

The URI (`mongodb://` or `mongodb+srv://`) names the user, as `mongodb://proctor_reader:…@127.0.0.1:27017/shop?authSource=shop`. It may not set `readPreference`, `readPreferenceTags`, `maxStalenessSeconds` or `readConcernLevel`, since the driver sets how it reads; `tlsInsecure`, `tlsAllowInvalidCertificates`, `tlsAllowInvalidHostnames`, `tlsDisableCertificateRevocationCheck` or `tlsDisableOCSPEndpointCheck`; `tlsCAFile`, since the binding's `ca_bundle` gives the CA; or an option the Go driver doesn't know, which it would ignore. `tls=true` connects over TLS (1.2 or later), trusting the system's roots or, with `ca_bundle`, the certificates of an absolute path to a PEM file of at most 1 MiB, for every connection whose URI uses TLS. A bad binding exits 3 (MONGO-04). Connecting and finding a server time out after 5 s.

At the start of a run the driver checks each connection's user (`proof read_only`, one for each connection, whose detail names the connection, MONGO-05). It runs `connectionStatus` with `showPrivileges`, and reports `proven` when every privilege the user holds, through every role it inherits, is `find`, `collStats` or `listIndexes` on a declared collection of the connection's database, or `listCollections` or `dbStats` on that database. Any other action, such as `insert`, `update`, `remove`, `createIndex` or `dropCollection`, a read of a collection that isn't declared, every collection of a database (as the built-in `read` role grants), another database, the cluster or any resource, is `failed`, and nothing runs (exit 4). A server that doesn't enforce access control is `failed` too, since nothing would stop the connection from writing: a connection authenticated as no user, or one whose user proves but whose `listDatabases` with `authorizedDatabases: false`, which needs a privilege the user doesn't hold, succeeds. The redis driver reports a user it can't prove `unproven` and goes ahead; the mongodb driver refuses it, as the postgres driver does (DB-04). A user that proves:

```js
use shop
db.createRole({ role: "proctor_reader", roles: [], privileges: [
  { resource: { db: "shop", collection: "orders" }, actions: ["find"] },
  { resource: { db: "shop", collection: "users" }, actions: ["find"] } ] })
db.createUser({ user: "proctor_reader", pwd: passwordPrompt(), roles: ["proctor_reader"] })
```

The ready check sends `ping` to each connection's database.

- `mongodb.find` (`connection`, `collection`, `filter`, `projection`, `sort`, `limit`; fact `count`, `documents`) and `mongodb.count` (`connection`, `collection`, `filter`; fact `count`). Policy `connections: { <name>: { database, collections, timeout } }`, with `database` and `collections` required; binding `<name>_uri_env` and `ca_bundle`. See [MongoDB checks](#mongodb-checks).

## Cassandra checks

The `cassandra` driver reads what the application stored in Apache Cassandra: `cassandra.query` runs one CQL `SELECT` on a table the policy declares and answers with its rows. It never writes. It refuses any other statement before sending it, and before the first scenario it proves that its role can only read the declared tables (DB-04). Its policy names, for each connection, a keyspace and the tables its steps may read:

```yaml
drivers:
  cassandra:
    official: cassandra
    policy:
      connections:
        shop: { keyspace: shop, tables: [users, orders_by_user] }
```

```yaml
- id: stored
  do: cassandra.query
  with:
    connection: shop
    query: SELECT email, tags FROM users WHERE id = ?
    args: ["${user_id}"]
  expect:
    equal:
      $.row_count: 1
      "$.rows[0].email": "ada-${run.id}@example.com"
      "$.rows[0].tags": [admin, beta]
```

- `cassandra.query`: `connection`, `query`, `args`; fact `row_count`, `rows`. Policy `connections: { <name>: { keyspace, tables, timeout, consistency } }`, with `keyspace` and `tables` required: `tables` lists 1 to 200 tables or materialized views of that keyspace (DB-07 refuses none), and the names are lower-case and unquoted, without the keyspace; a keyspace of Cassandra's own, `system` or `system_*`, is refused (CASSANDRA-03). Binding `hosts`, `datacenter`, `username` or `username_env`, `password_env`, `tls` and `ca_bundle` (see [The cassandra binding and role](#the-cassandra-binding-and-role)).
- The query is one `SELECT`, `SELECT DISTINCT` or `SELECT JSON` from one table, written `table` or `<keyspace>.table` with the connection's keyspace, unquoted or in double quotes as Cassandra stores it. Any other statement, such as `INSERT`, `UPDATE`, `DELETE`, `BATCH`, `TRUNCATE` or a schema, role or `USE` statement, and a second statement after `;`, is refused (exit 3, CASSANDRA-01), and so is a table the connection doesn't declare or one in another keyspace (CASSANDRA-02); a keyspace of Cassandra's own, `system` or `system_*`, can't be read at all. The driver reads strings, `$$` strings, quoted names and comments as CQL does, so a `FROM` or `;` inside one doesn't count, and checks the query again before sending it: a query it refuses then is ERROR `invalid_request`, with nothing sent.
- Values go in `args`, one for each `?` in the query (DB-01 counts them), and the query can't hold `${...}` (DB-01). Each value is converted to the type Cassandra expects at its `?`: text for text, ascii and varchar, a uuid or timeuuid, an inet, a date (`2026-01-02`), a time (`15:04:05.123`), a blob (standard base64) and a timestamp (RFC 3339, or a number of milliseconds since 1970); a number, or digits as text, for the integer types, varint, float, double and decimal; `true` or `false` for boolean; and a list of such values for `IN ?` or a list or set column. A `?` of a map, tuple, user-defined type, duration or vector can't be bound, and a value of the wrong type is ERROR `invalid_request`, with nothing read.
- Each declared table must be read by a step of the suite (CASSANDRA-02), so the policy reaches no table the checks don't need.
- A read is sent at the connection's `consistency`, `each_quorum` by default: a majority of the replicas in every data center. Such a read sees what a `QUORUM` write left, since that write holds a majority in at least one data center, and what a `LOCAL_QUORUM` write in any data center left; on one data center it is `QUORUM`. `quorum` and `local_quorum` see those writes only when the cluster has one data center, or, for `local_quorum`, when the application writes in the binding's `datacenter`. `all` waits for every replica, so one node down fails the read. `one`, `local_one`, `two` and `three` can miss a write the application has just made, so a claim that a row is absent could pass on a replica that hasn't seen it. `local_quorum` and `local_one` need the binding's `datacenter` (CASSANDRA-04), and the step's summary names the level.
- `timeout` (default 5s, at most 1m; DB-08 refuses another) is the most a query call on the connection takes, connecting included; it is the deadline of a step without a `timeout` of its own, and validation refuses a step `timeout` longer than it (exit 3, TIME-13), since the driver stops the query 250 ms before the deadline anyway. Connecting times out after 5 s.
- The driver reads 1,000 rows a page and keeps at most 10,000 rows and 12 MiB of them as JSON: more rows is ERROR `unsupported_result`, and more bytes `response_too_large`, so narrow the query with `WHERE` or `LIMIT`. Two columns of the same name are ERROR `unsupported_result`; tell them apart with `AS`.
- `cassandra.query` is a verification step, refused in setup (FIX-03), and needs an expectation (EXE-03); it saves values only when it expects exactly one row (EXE-02). Its target is `<connection>/<table>`, so it counts as an act's state check through a `relations` entry that names the table or the whole connection, such as `{ driver: cassandra, target: shop/users }` or `{ driver: cassandra, target: shop }` ([Database targets](#database-targets)).

### Cassandra values

| CQL type | In the fact |
|---|---|
| `text`, `ascii`, `varchar` | text |
| `tinyint`, `smallint`, `int`, `bigint`, `counter`, `varint` | a number, every digit kept |
| `float`, `double`, `decimal` | a number; a decimal keeps its scale (`19.990`), and `NaN`, `Infinity` and `-Infinity` read as text |
| `boolean` | `true` or `false` |
| `uuid`, `timeuuid` | lower-case text, `123e4567-e89b-12d3-a456-426614174000` |
| `timestamp` | text in UTC with milliseconds, `2026-01-02T03:04:05.678Z`, the form of `${time.now:rfc3339_ms}` |
| `date` | `2026-01-02` |
| `time` | `07:30:00.25`, with a fraction of up to nine digits only when it isn't zero |
| `duration` | `1mo2d3h4m5s6ms`, as CQL writes it, with `-` before a negative one |
| `inet` | `10.0.0.1` |
| `blob` | standard base64 |
| `list`, `set` | an array; a set in the order Cassandra keeps it, sorted |
| `map` | an object, each key as text, so the key `1` of a `map<int, text>` reads as `"1"` |
| `tuple` | an array; a tuple whose elements are all null reads as `null` |
| user-defined type | an object by field name, a field the value lacks as `null` |
| `vector` | an array |

A missing value reads as `null`, and so does an empty collection, which Cassandra stores as no value. A column of another type, such as a custom type, is ERROR `unsupported_result`; cast it with `CAST(... AS text)`.

### The cassandra binding and role

The binding names the cluster and the role. The password comes only from the environment, never from YAML:

```yaml
drivers:
  cassandra:
    hosts: ["127.0.0.1:9042"]
    datacenter: datacenter1
    username: proctor_reader
    password_env: CASSANDRA_PASSWORD
```

`hosts` lists 1 to 16 nodes as `host` or `host:port`, port 9042 by default. `datacenter` sends every read to that data center's nodes. `username`, or `username_env`, and `password_env` are required. `tls: true` connects over TLS 1.2 or later and checks each node's certificate against its host name, trusting the system's roots or, with `ca_bundle`, the certificates of an absolute path to a PEM file of at most 1 MiB. A bad binding exits 3 (CASSANDRA-04).

Before the first scenario the driver checks its role (`proof read_only`, DB-04). It reads `LIST ROLES OF` and `LIST ALL PERMISSIONS OF` the role, which include the roles it holds, and the declared keyspaces' tables and materialized views from `system_schema`. The proof is `proven` when no role in that chain is a superuser, every permission is `SELECT` or `DESCRIBE`, and `SELECT` reaches only declared tables: it is granted on a declared table, or on a keyspace whose tables and views are all declared. Otherwise it is `failed` and nothing runs (exit 4), naming each problem: `MODIFY`, `CREATE`, `ALTER`, `DROP`, `AUTHORIZE`, `EXECUTE`, `UNMASK` or `SELECT_MASKED` on any resource; `SELECT` on a table the policy doesn't declare, on a keyspace with such a table, or on all keyspaces; a superuser; and a declared table that doesn't exist. A cluster that lets the driver in without asking for a password (`AllowAllAuthenticator`), or refuses to list permissions (`AllowAllAuthorizer`), lets any client write, so the proof fails there too: the check never goes ahead unproven, as the postgres driver's doesn't. A role that proves:

```sql
CREATE ROLE proctor_reader WITH LOGIN = true AND PASSWORD = '…';
GRANT SELECT ON TABLE shop.users TO proctor_reader;
GRANT SELECT ON TABLE shop.orders_by_user TO proctor_reader;
```

The ready check connects to each connection's keyspace and reads `system.local`. A wrong username or password isn't retried; a keyspace that doesn't exist yet is retried until `--ready-timeout`, so an application that creates its schema as it starts can be waited for. Cassandra caches roles and permissions, for 2 s by default (`roles_validity` and `permissions_validity`), so a grant changed just before the run may show only after that.

## Redis checks

The `redis` driver reads what the application stored in Redis, such as a cache entry, a session or a rate-limit counter, and when it expires: `redis.key` reads one key and `redis.keys` lists the keys that match a pattern. It also receives what the application publishes on Pub/Sub channels, such as a cache invalidation sent to every instance (see [Pub/Sub](#pubsub)). Every operation observes, and the driver sends only read commands, `SUBSCRIBE` and `PSUBSCRIBE`; it never publishes. Its policy lists the key patterns, in Redis's glob syntax, that steps may read, and the channel patterns they may subscribe to; give `keys`, `channels` or both:

```yaml
drivers:
  redis:
    official: redis
    policy:
      keys: ["session:*", "ratelimit:*"]
      channels: ["cache.invalidate", "orders.*"]
```

```yaml
- id: session-stored
  do: redis.key
  with: { key: "session:${sid}" }
  expect:
    equal: { $.exists: true, $.type: hash, $.value.user_id: "${alice.id}" }
    differs: { $.ttl_ms: -1 }
- id: counters
  do: redis.keys
  with: { match: "ratelimit:${run.id}:*" }
  expect:
    equal: { $.count: 1, $.overflow: false }
```

- A `key` or `match` must lie inside one policy pattern whatever text each `${...}` stands for (exit 3, REDIS-03): `session:${sid}` is inside `session:*`, and `*${sid}` isn't. At run time the key, or the match with its values inserted, is checked again, and one outside is ERROR `invalid_request` with nothing read. Every pattern must be used by a step (REDIS-03), and a malformed `key` or `match` is refused (REDIS-01).
- A `redis.keys` match must hold `${run.id}` or a saved value (exit 3, REDIS-02), so it can't list other runs' keys. It uses `SCAN`, never `KEYS`, and stops at 1,000 keys or at the step's deadline with `overflow: true`; then every claim on `$.keys` or `$.count` but `any` and `present` fails.
- In `redis.key`'s fact, a string's `value` is text, with `value_json` when it parses as JSON (`"5"` gives `5`); a hash is an object; a list is an array in order; a set is a sorted array; a zset is an array of `{ member, score }` by score (`inf` and `-inf` as text). `size` is a string's bytes or the number of elements, and `ttl_ms` is −1 without an expiry. A missing key has `exists: false`, `type: none`, `value: null` and `ttl_ms: -2`. Another type, such as a stream, or a value that isn't UTF-8 is ERROR `unsupported_result`.
- A value over 64 KiB sets `value_truncated` and `overflow`. A list or zset keeps the elements before the cut, so every claim on the whole `$.value` but `any` and `present` fails; a string, hash or set reads `value: null`, so every claim on its content fails, and the step's response excerpt shows a string's first 4 KiB.
- Both reads are verification steps, refused in setup (FIX-03), and need an expectation (EXE-03). They count as an act's state check through a `relations` entry, such as `{ driver: redis, target: "key/session:{}" }`.
- `ttl_ms` changes between runs, so a transcript needs a `scrub` rule with `path: $.ttl_ms`.

The binding names the server and the user. The password comes only from the environment, never from YAML:

```yaml
drivers:
  redis:
    address: 127.0.0.1:6379
    username: proctor
    password_env: REDIS_PASSWORD
```

Instead of `address`, `sentinel: { addresses: ["127.0.0.1:26379"], master: mymaster }` finds the master through Sentinel. `db` selects a database, and `tls: true` connects over TLS (1.2 or later), trusting the system's roots or, with `ca_bundle`, the certificates of an absolute path to a PEM file. A bad binding exits 3 (REDIS-04).

At the start of a run the driver checks that its user can't write (`proof read_only`, REDIS-05). With Redis 6 or later it reads the user's rules with `ACL WHOAMI` and `ACL GETUSER`, so the user needs `+acl|whoami +acl|getuser` besides `+@read`, and `+select` for a `db` other than 0. It reports `proven` when the rules allow only `@read`, `SUBSCRIBE`, `PSUBSCRIBE` and a few connection commands, every key pattern lies inside the policy's `keys`, and, for a user that may subscribe, every channel pattern lies inside its `channels`; selectors are checked the same way. A user that can do more, a user that may not run those two commands and a server without ACL are `unproven`, and the run goes ahead; an error from the check is `failed`, and the run stops (exit 4). Rules such as `+@all -@write`, which still allow `CONFIG SET` and `ACL SETUSER`, are `unproven`, and so is a user that may publish, with `+publish` or `+@pubsub`, which holds it.

To subscribe, the user needs `+subscribe`, `+psubscribe` for patterns, and the channels as `&<pattern>` (Redis 6.2 or later; from 7.0 a new user has none). Redis takes a `PSUBSCRIBE` pattern only when it is one of the user's `&` patterns as written, so `&orders.*` allows `patterns: ["orders.*"]` and not `orders.eu.*`. A subscription the user may not open is ERROR `query_error`, naming what to grant. A user that proves:

```sh
ACL SETUSER proctor on >… resetkeys ~session:* ~ratelimit:* resetchannels &cache.invalidate &orders.* -@all +@read +acl|whoami +acl|getuser +subscribe +psubscribe
```

The ready check asks for the server's mode with `HELLO`, which every user may send, and refuses a node of a Redis Cluster, since a node holds only a part of the keys. It then sends `PING` and counts a `NOPERM` answer to it as the server being up, so the user needs no `+ping`.

- `redis.key` (`key`; fact `exists`, `type`, `value`, `value_json`, `size`, `ttl_ms`, `value_truncated`, `overflow`, `overflow_reason`), `redis.keys` (`match`; fact `count`, `keys`, `overflow`, `overflow_reason`), `redis.subscribe` (with `as`; `channels`, `patterns`; fact `subscribed`, `channels`, `patterns`) and `redis.messages` (with `on`; `text_contains`; fact `count`, `messages` with `channel`, `pattern`, `text`, `base64`, `json`, `overflow`, `overflow_reason`, `closed`, `close_reason`). Policy `keys` and `channels`, at least one of them, each 1 to 64 patterns of at most 1,024 bytes; binding `address` or `sentinel` (`addresses`, at most 16, and `master`), `db`, `username` (needs `password_env`), `password_env`, `tls` and `ca_bundle` (at most 1 MiB, with `tls` only). Connections time out after 3 s, and each command after 5 s or at the step's deadline; the step's deadline bounds the whole read, so a longer step `timeout` lets `redis.keys` scan longer or a large value finish reading, and isn't refused; a key that changes type while it is read is read again once. See [Redis checks](#redis-checks).

### Pub/Sub

A message published on a channel reaches only the clients subscribed at that moment, so subscribe before the act: `redis.subscribe` opens a subscription, a handle named with `as`, and `redis.messages` on it (`on`) answers with what it has received since. A relation makes the read the state check of the request that changed the role:

```yaml
# proctor/proctor.yaml
relations:
  - act: { driver: http, target: "/api/roles/{}" }
    shows:
      - { driver: redis, target: channel/cache.invalidate }
```

```yaml
- id: listen
  do: redis.subscribe
  as: invalidations
  with: { channels: [cache.invalidate] }
  expect: { equal: { $.subscribed: true } }
- id: change-role
  do: http.request
  identity: admin
  with: { method: PUT, path: "/api/roles/r-${run.id}", body: { permissions: [orders.read] } }
  expect: { equal: { $.status: 200, $.body.permissions: [orders.read] } }
- id: broadcast
  do: redis.messages
  on: invalidations
  with: { text_contains: "r-${run.id}" }
  eventually: { within: 5s, every: 200ms }
  expect:
    any: { $.messages: { channel: cache.invalidate, json.event: role.changed, json.role: "r-${run.id}" } }
```

- `redis.subscribe` takes `channels`, subscribed with `SUBSCRIBE`, and `patterns`, Redis glob patterns subscribed with `PSUBSCRIBE`: 1 to 16 entries together, none repeated (exit 3, REDIS-01). It returns once the server has confirmed each one, so the subscription receives every message published after the step. Its fact is `subscribed`, `channels` and `patterns`.
- A channel must lie inside one `channels` pattern of the policy whatever text each `${...}` stands for, and so must every channel a pattern can match (exit 3, REDIS-03): `orders.${id}` and `orders.eu.*` lie inside `orders.*`, and `*` doesn't. At run time the channels and patterns, with their values inserted, are checked again, and one outside is ERROR `invalid_request` with nothing subscribed. Every `channels` pattern must be used by a step (REDIS-03).
- `redis.messages` answers at once with every message the subscription has kept, oldest first: `count`, `messages`, `overflow` and `overflow_reason`, `closed` and `close_reason`. A message has `channel`, `pattern` when a pattern matched it, `text`, or `base64` for a payload that isn't UTF-8 text, and `json` when the text parses as JSON. `text_contains` keeps only the messages whose payload holds that text. Wait for messages with `eventually`, `consistently` or `never`; TIME-14 applies (see [Streams](apis.md#streams)).
- A channel is shared: the subscription receives what every client publishes on it while it is open, other scenarios' and other runs' included. Scope the read with `text_contains` holding `${run.id}` or a saved value, or require such a value in `any`. A value the act publishes and the read matches without either is refused (FIX-05), and a `text_contains` that holds one satisfies it.
- A subscription keeps the first 10,000 messages and 12 MiB of them, each counting the larger of its size and its size in the fact, so an answer always fits the driver protocol's 16 MiB message. Past a limit, or once its connection is lost (`closed: true`, with the cause in `close_reason`; the driver doesn't connect again), `overflow` is true and every claim on `$.messages` or `$.count` but `any` and `present` fails, naming the reason, since a message left out could hold what `none` rules out.
- The subscription closes at the end of its scenario, passed, failed or errored, and the driver keeps at most 16 open at once. A message published before the subscription opened isn't received, so subscribe before the act: a `none` on a read of a later subscription would pass whatever the act published. Pub/Sub doesn't depend on `db`, and through Sentinel the driver subscribes on the master.
- Both steps are verification steps, refused in setup (FIX-03), and need an expectation (EXE-03). `redis.subscribe` never counts as a state check. `redis.messages` reads its subscription's `channel/<channel>` and `pattern/<pattern>` (each `${...}` as `{}`) and counts as an act's state check through a `relations` entry, such as `{ driver: redis, target: channel/cache.invalidate }`.
