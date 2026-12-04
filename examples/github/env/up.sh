#!/bin/sh
set -eu
. "${PROCTOR_KIT_DIR:?run this from proctor run or proctor env up}/proctor-env.sh"

identities="alice bob"

APP_IMAGE=${APP_IMAGE:?set APP_IMAGE to the application image: the workflow passes it with --environment-var, and locally export it}
APP_PORT=$(proctor_port 0)
IDP_PORT=$(proctor_port 1)
export APP_IMAGE APP_PORT IDP_PORT
proctor_compose_up "$PWD/proctor/environments/compose.verify.yaml"

built=$(docker image inspect --format '{{.Id}}' "$APP_IMAGE") || proctor_fail "can't read the ID of $APP_IMAGE"
if [ -n "${APP_BUILT_DIGEST:-}" ] && [ "$built" != "$APP_BUILT_DIGEST" ]; then
	proctor_fail "$APP_IMAGE is $built, not $APP_BUILT_DIGEST, the image the build job built"
fi
running=$(docker inspect --format '{{.Image}}' "$(proctor_compose ps -q app)") || proctor_fail "can't read the image the app container runs"

lines=
for id in $identities; do
	printf '%s' "$id" | grep -qE '^[a-z][a-z0-9_]*$' || proctor_fail "each name in identities must be lower-case letters, digits and _"
	token=$(curl -fsS --max-time 10 -H 'Host: idp:8080' \
		--data-urlencode grant_type=client_credentials --data-urlencode "client_id=$id" \
		--data-urlencode client_secret=unused --data-urlencode scope=app \
		"http://127.0.0.1:$IDP_PORT/proctor/token" | jq -r '.access_token // empty') || token=
	[ -n "$token" ] || proctor_fail "the environment's identity provider gave no token for $id"
	var="APP_$(printf '%s' "$id" | tr '[:lower:]' '[:upper:]')_TOKEN"
	proctor_env "$var" "$token"
	lines="$lines  $id: { token_env: $var, values: { user_id: \"$id\" } }
"
done

proctor_write "$PROCTOR_INSTANCE_DIR/binding.yaml" <<YAML
environment: $PROCTOR_INSTANCE_NAME
disposable: true
drivers:
  http: { base_url: "http://127.0.0.1:$APP_PORT", user_agent: proctor-ci/0 }
image: { built_digest: "$built", running_digest: "$running" }
identities:
$lines
YAML
