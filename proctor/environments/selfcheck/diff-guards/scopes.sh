#!/bin/sh
. proctor/environments/selfcheck/diff-guards/lib.sh
base <<'Y'
project: scopes
manifest: manifest.yaml
drivers:
  cli: { official: cli, policy: { commands: { ok: { program: echo, args: [hello], kind: observe } } } }
  table: { official: dynamodb, policy: { tables: { orders: shop-orders, users: shop-users } } }
  queue: { official: sqs, policy: { queues: { jobs: shop-jobs } } }
  db: { official: postgres, policy: { connections: { shop: { schemas: [public], objects: [orders] } } } }
  docs: { official: mongodb, policy: { connections: { shop: { database: shop, collections: [orders] }, old: { database: shop, collections: [users, carts] } } } }
Y
edited alias-added
change proctor.yaml 's/users: shop-users/&, cards: shop-cards/'
shown
edited alias-names-another
change proctor.yaml 's/orders: shop-orders/orders: shop-cards/'
shown
edited alias-gone
change proctor.yaml 's/, users: shop-users//'
shown
edited first-queue
change "../../base/$folder/proctor.yaml" 's/policy: { queues.*/policy: { queues: {} } }/'
shown
edited names-swapped
change proctor.yaml 's/orders: shop-orders, users: shop-users/orders: shop-users, users: shop-orders/'
shown
edited connection-added
change proctor.yaml 's/objects: \[orders\] }/&, bank: { schemas: [public], objects: [cards, limits] }/'
shown
edited connection-gone
change proctor.yaml 's/, old: { database.*carts\] }//'
shown
