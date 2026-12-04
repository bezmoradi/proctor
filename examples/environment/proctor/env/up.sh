#!/bin/sh
set -eu
umask 077

fail() {
	echo "up.sh: $*" >&2
	exit 1
}

missing=
for tool in curl docker proctor-sim-http; do
	command -v "$tool" >/dev/null || missing="$missing $tool"
done
[ -z "$missing" ] || fail "these aren't on PATH:$missing"

here=$(cd "$(dirname "$0")" && pwd)
envdir=$(cd "$here/../environments" && pwd)
port() { echo $((${ENV_EXAMPLE_PORT_BASE:-20000} + (PROCTOR_INSTANCE - 1) * 100 + $1)); }
q() { printf "'%s'" "$(printf '%s' "$1" | sed "s/'/''/g")"; }

EMULATOR_PORT=$(port 0)
status_port=$(port 1)
export EMULATOR_PORT

docker compose --project-name "$PROCTOR_INSTANCE_NAME" --file "$envdir/aws.compose.yaml" \
	up --detach --wait --wait-timeout 120

for v in $(env | sed -n 's/^\(AWS_[A-Za-z0-9_]*\)=.*/\1/p'); do
	unset "$v"
done
export AWS_ENDPOINT_URL="http://127.0.0.1:$EMULATOR_PORT" AWS_REGION=us-east-1 AWS_DEFAULT_REGION=us-east-1 \
	AWS_ACCESS_KEY_ID=emulatorlocal AWS_SECRET_ACCESS_KEY=emulator-local-not-a-secret \
	AWS_CONFIG_FILE=/dev/null AWS_SHARED_CREDENTIALS_FILE=/dev/null AWS_EC2_METADATA_DISABLED=true

sign() {
	echo "AWS4-HMAC-SHA256 Credential=$AWS_ACCESS_KEY_ID/20000101/$AWS_REGION/$1/aws4_request, SignedHeaders=host, Signature=0"
}
account=$(curl -sS --noproxy '*' --max-time 10 -H "Authorization: $(sign sts)" \
	--data 'Action=GetCallerIdentity&Version=2011-06-15' "$AWS_ENDPOINT_URL/" |
	sed -n 's:.*<Account>\([0-9]*\)</Account>.*:\1:p') || account=
[ "$account" = 000000000000 ] ||
	fail "$AWS_ENDPOINT_URL answered for account '$account', not the emulator's 000000000000; nothing more is sent to it"
echo "up.sh: $AWS_ENDPOINT_URL is the emulator's account 000000000000"

curl -fsS --noproxy '*' --max-time 30 -o /dev/null -H "Authorization: $(sign dynamodb)" \
	-H 'X-Amz-Target: DynamoDB_20120810.CreateTable' -H 'Content-Type: application/x-amz-json-1.0' \
	--data-binary @- "$AWS_ENDPOINT_URL/" <<'JSON' || fail "the emulator didn't make the notes table"
{
  "TableName": "notes",
  "AttributeDefinitions": [{"AttributeName": "id", "AttributeType": "S"}],
  "KeySchema": [{"AttributeName": "id", "KeyType": "HASH"}],
  "BillingMode": "PAY_PER_REQUEST"
}
JSON

proctor-sim-http --routes "$envdir/status.yaml" --addr "127.0.0.1:$status_port" \
	</dev/null >>"$PROCTOR_INSTANCE_DIR/status.log" 2>&1 &
echo $! >"$PROCTOR_INSTANCE_DIR/status.pid"

tries=0
until curl -fs --noproxy '*' -o /dev/null --max-time 2 "http://127.0.0.1:$status_port/v1/status"; do
	tries=$((tries + 1))
	if [ "$tries" -ge 30 ]; then
		tail -n 20 "$PROCTOR_INSTANCE_DIR/status.log" >&2
		fail "the status service didn't answer on 127.0.0.1:$status_port within 30 s; its log's last lines are above"
	fi
	sleep 1
done
echo "up.sh: the status service answers on 127.0.0.1:$status_port"

printf 'ENV_EXAMPLE_AWS_KEY=%s\nENV_EXAMPLE_AWS_SECRET=%s\n' "$AWS_ACCESS_KEY_ID" "$AWS_SECRET_ACCESS_KEY" >>"$PROCTOR_ENV_FILE"

cat >"$PROCTOR_INSTANCE_DIR/binding.yaml.part" <<YAML
environment: $(q "$PROCTOR_INSTANCE_NAME")
disposable: true
drivers:
  notes:
    endpoint: $(q "$AWS_ENDPOINT_URL")
    region: us-east-1
    access_key_env: ENV_EXAMPLE_AWS_KEY
    secret_key_env: ENV_EXAMPLE_AWS_SECRET
  status:
    base_url: $(q "http://127.0.0.1:$status_port")
    user_agent: env-example/1
YAML
mv -f "$PROCTOR_INSTANCE_DIR/binding.yaml.part" "$PROCTOR_INSTANCE_DIR/binding.yaml"
