#!/bin/sh
set -eu
. "${PROCTOR_KIT_DIR:?run this from proctor run, or see examples/environment/README.md}/proctor-env.sh"

here=$(cd "$(dirname "$0")" && pwd)
command -v proctor-sim-http >/dev/null 2>&1 || proctor_fail "proctor-sim-http isn't on PATH; build Proctor with scripts/build.sh and put its folder first on PATH"

aws_port=$(proctor_port 0)
status_port=$(proctor_port 1)

proctor_aws_up "$aws_port" us-east-1
proctor_aws_call dynamodb DynamoDB_20120810.CreateTable '{
  "TableName": "notes",
  "AttributeDefinitions": [{"AttributeName": "id", "AttributeType": "S"}],
  "KeySchema": [{"AttributeName": "id", "KeyType": "HASH"}],
  "BillingMode": "PAY_PER_REQUEST"
}' >/dev/null

proctor_start status proctor-sim-http --routes "$here/../environments/status.yaml" --addr "127.0.0.1:$status_port"
proctor_wait_http "http://127.0.0.1:$status_port/v1/status" 30 status

proctor_env KIT_EXAMPLE_AWS_KEY "$AWS_ACCESS_KEY_ID"
proctor_env KIT_EXAMPLE_AWS_SECRET "$AWS_SECRET_ACCESS_KEY"

aws_endpoint=$(proctor_yaml "$AWS_ENDPOINT_URL")
status_url=$(proctor_yaml "http://127.0.0.1:$status_port")
proctor_write "$PROCTOR_INSTANCE_DIR/binding.yaml" <<YAML
environment: kit-example-$PROCTOR_INSTANCE
disposable: true
drivers:
  notes:
    endpoint: $aws_endpoint
    region: us-east-1
    access_key_env: KIT_EXAMPLE_AWS_KEY
    secret_key_env: KIT_EXAMPLE_AWS_SECRET
  status:
    base_url: $status_url
    user_agent: kit-example/1
YAML
