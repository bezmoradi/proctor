#!/bin/sh
set -eu
store=$1 id=$2
case $id in
'' | *[!A-Za-z0-9-]*) echo "write.sh: id $id isn't letters, digits and -" >&2; exit 2 ;;
esac
user_sql="INSERT INTO users (id, email, active, balance, created) VALUES ('$id', '$id@example.test', TRUE, 12.50, '2026-01-02 03:04:05.678')"
redis() { docker exec proctor-drivers-redis redis-cli -p 28379 --user writer --pass drivers-writer --no-auth-warning "$@"; }
case $store in
mysql) docker exec proctor-drivers-mysql mysql -uwriter -pdrivers-writer shop -e "$user_sql" ;;
mariadb) docker exec proctor-drivers-mariadb mariadb -uwriter -pdrivers-writer shop -e "$user_sql" ;;
mongo)
  docker exec proctor-drivers-mongo mongosh --quiet --port 27018 -u writer -p drivers-writer --authenticationDatabase shop shop --eval \
    "db.orders.insertOne({ number: '$id', status: 'paid', total: NumberDecimal('19.90'), items: [{ sku: 'A1', quantity: 2 }], created: ISODate('2026-12-01T09:00:00.123Z') })" ;;
cassandra)
  docker exec proctor-drivers-cassandra cqlsh -u writer -p drivers-writer -e \
    "INSERT INTO shop.users (id, email, tags, balance, seen) VALUES ('$id', '$id@example.test', ['admin', 'beta'], 19.990, '2026-01-02T03:04:05.678Z')" ;;
sqlite)
  python3 -I -c 'import sqlite3, sys
c = sqlite3.connect(sys.argv[1])
c.execute("INSERT INTO notes VALUES (?, ?, 3, 4.5, ?)", (sys.argv[2], "note " + sys.argv[2], bytes([0, 1])))
c.commit()' "$SQLITE_DB" "$id" ;;
redis)
  redis HSET "drv:session:$id" user "u-$id" role admin >/dev/null
  redis EXPIRE "drv:session:$id" 600 >/dev/null
  redis SET "drv:count:$id" 5 >/dev/null
  redis RPUSH "drv:list:$id" a b c >/dev/null ;;
publish) redis PUBLISH drv.events "{\"event\":\"changed\",\"id\":\"$id\"}" >/dev/null ;;
*) echo "write.sh: unknown store $store" >&2; exit 2 ;;
esac
echo "wrote $store $id"
