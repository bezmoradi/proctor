db = db.getSiblingDB("shop");
db.createRole({ role: "proctor_reader", roles: [], privileges: [{ resource: { db: "shop", collection: "orders" }, actions: ["find"] }] });
db.createUser({ user: "reader", pwd: "drivers-reader", roles: ["proctor_reader"] });
db.createUser({ user: "writer", pwd: "drivers-writer", roles: [{ role: "readWrite", db: "shop" }] });
