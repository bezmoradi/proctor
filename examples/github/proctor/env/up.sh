#!/bin/sh
set -eu
umask 077

identities="alice bob"

fail() {
	echo "up.sh: $*" >&2
	exit 1
}

missing=
for tool in curl docker jq; do
	command -v "$tool" >/dev/null || missing="$missing $tool"
done
[ -z "$missing" ] || fail "these aren't on PATH:$missing"

here=$(cd "$(dirname "$0")" && pwd)
port() { echo $((20000 + (PROCTOR_INSTANCE - 1) * 100 + $1)); }
compose() { docker compose --project-name "$PROCTOR_INSTANCE_NAME" --file "$here/../environments/compose.verify.yaml" "$@"; }

if [ -z "${APP_IMAGE:-}" ]; then
	[ "$(pwd -P)" = "$(cd "$PROCTOR_CHECKOUT" && pwd -P)" ] || fail "no APP_IMAGE: the workflow passes it with --environment-var"
	APP_IMAGE="app:$PROCTOR_INSTANCE_NAME"
	docker build --tag "$APP_IMAGE" "$PROCTOR_CHECKOUT"
fi
built=$(docker image inspect --format '{{.Id}}' "$APP_IMAGE") || fail "can't read the ID of $APP_IMAGE"
if [ -n "${APP_BUILT_DIGEST:-}" ] && [ "$built" != "$APP_BUILT_DIGEST" ]; then
	fail "$APP_IMAGE is $built, not $APP_BUILT_DIGEST, the image the build job built"
fi

APP_PORT=$(port 0)
IDP_PORT=$(port 1)
export APP_IMAGE APP_PORT IDP_PORT
compose up --detach --wait --wait-timeout 120
running=$(docker inspect --format '{{.Image}}' "$(compose ps -q app)") || fail "can't read the image the app container runs"

deadline=$(($(date +%s) + 60))
until curl -fs --noproxy '*' -o /dev/null --max-time 2 -H 'Host: idp:8080' "http://127.0.0.1:$IDP_PORT/proctor/.well-known/openid-configuration"; do
	[ "$(date +%s)" -lt "$deadline" ] || fail "the environment's identity provider didn't answer within a minute; its log: docker compose --project-name $PROCTOR_INSTANCE_NAME logs idp"
	sleep 0.1
done

lines=
for id in $identities; do
	printf '%s' "$id" | grep -qE '^[a-z][a-z0-9_]*$' || fail "each name in identities must be lower-case letters, digits and _"
	token=$(curl -fsS --noproxy '*' --max-time 10 -H 'Host: idp:8080' \
		--data-urlencode grant_type=client_credentials --data-urlencode "client_id=$id" \
		--data-urlencode client_secret=unused --data-urlencode scope=app \
		"http://127.0.0.1:$IDP_PORT/proctor/token" | jq -r '.access_token // empty') || token=
	case $token in
	'' | *[!A-Za-z0-9._~+/=-]*) fail "the environment's identity provider gave no usable token for $id" ;;
	esac
	var="APP_$(printf '%s' "$id" | tr '[:lower:]' '[:upper:]')_TOKEN"
	printf '%s=%s\n' "$var" "$token" >>"$PROCTOR_ENV_FILE"
	lines="$lines  $id: { token_env: $var, values: { user_id: \"$id\" } }
"
done

cat >"$PROCTOR_INSTANCE_DIR/binding.yaml.part" <<YAML
environment: $PROCTOR_INSTANCE_NAME
drivers:
  http: { base_url: "http://127.0.0.1:$APP_PORT", user_agent: proctor-ci/0, ready_path: /healthz }
image: { built_digest: "$built", running_digest: "$running" }
identities:
$lines
YAML
mv -f "$PROCTOR_INSTANCE_DIR/binding.yaml.part" "$PROCTOR_INSTANCE_DIR/binding.yaml"
