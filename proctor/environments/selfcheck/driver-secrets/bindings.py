from talk import Driver, message

SECRET = "invented-key-1"
DRIVERS = {
    "mysql": ({"connections": {"shop": {"objects": ["orders"]}}}, "shop_dsn", [
        f"shop:{SECRET}(127.0.0.1:3306)/shop",
        f"shop:{SECRET}/shop",
        f"shop:a/{SECRET}%zz@tcp(127.0.0.1:3306)",
        f"shop:a/b?tls={SECRET}@tcp(127.0.0.1:3306)",
        f"shop:a/b?parseTime={SECRET}@tcp(127.0.0.1:3306)",
    ]),
    "postgres": ({"connections": {"shop": {"objects": ["orders"]}}}, "shop_dsn", [
        f"postgres://shop:{SECRET}",
        f"postgres://shop:a/{SECRET}@127.0.0.1:5432/shop",
    ]),
    "mongodb": ({"connections": {"shop": {"database": "shop", "collections": ["orders"]}}}, "shop_uri", [
        f"mongodb://shop:{SECRET}",
        f"mongodb://shop:{SECRET}/?tls=true",
        f"mongodb://shop:a/{SECRET}@127.0.0.1/",
        f"mongodb://shop:a@{SECRET}@127.0.0.1/",
        f"mongodb://shop:a:{SECRET}@127.0.0.1/",
        f"mongodb://shop:%zz{SECRET}@127.0.0.1/",
    ]),
}
for name, (policy, key, strings) in DRIVERS.items():
    for string in strings:
        driver = Driver(name, policy, {}, {key: string})
        answer = driver.configured if "error" in driver.configured else driver.ready()
        print(f"{name} {string.replace(SECRET, 'KEY')}: {message(answer).replace(SECRET, 'SHOWN')}")
        driver.end()
