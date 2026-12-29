#!/bin/sh
set -e
cd "$(dirname -- "$0")/.."
usage() {
	echo "usage: scripts/check-examples.sh init|sample|python|language|self|environment|environment-left|drivers|failures|refused|sandbox|github <folder of the built programs> <folder for reports>" >&2
	exit 2
}
[ $# = 3 ] || usage
bin=$(cd "$2" && pwd -P)
out=$(cd "$3" && pwd -P)
export PATH="$bin:$PATH" PROCTOR_NO_UPDATE_CHECK=1

case $1 in
init)
	mkdir "$out/init-check"
	cd "$out/init-check"
	git init -q
	proctor init
	proctor validate
	;;
sample)
	proctor validate -c examples/sample/proctor/proctor.yaml
	proctor run -c examples/sample/proctor/proctor.yaml --report "$out/sample-report.json"
	;;
python)
	config=examples/driver-python/proctor/proctor.yaml
	proctor validate -c "$config"
	proctor run -c "$config"
	proctor validate --drivers-in-images -c "$config"
	proctor run --drivers-in-images -c "$config" --report "$out/python-report.json"
	origin=$(jq -r '.drivers[] | select(.name == "status") | .origin' "$out/python-report.json")
	if [ "$origin" != image ]; then
		echo "check-examples: the Python example driver's origin is \"$origin\", not image: --drivers-in-images didn't run it in its pinned image."
		exit 1
	fi
	;;
language)
	config=examples/language-python/proctor/proctor.yaml
	proctor validate -c "$config"
	proctor run -c "$config"
	code=0
	proctor prove -c "$config" --report "$out/language-report.json" || code=$?
	got=$(jq -c '[.proofs[] | [.id, .verdict]]' "$out/language-report.json")
	want='[["DISCOUNT-1","PROVEN"],["SPLIT-1","PROVEN"],["SPLIT-2","BROKEN"],["BONUS-1","PROVEN"],["CAPPED-1","UNKNOWN"]]'
	if [ "$code" != 1 ] || [ "$got" != "$want" ]; then
		echo "check-examples: the Python functions' proofs exited $code, not 1, or were $got, not $want."
		exit 1
	fi
	left=$(git status --porcelain --ignored examples/language-python | grep __pycache__ || true)
	if [ -n "$left" ]; then
		echo "check-examples: running the Python functions left $left in the working tree."
		exit 1
	fi
	;;
self)
	sh scripts/place-z3.sh "$bin"
	proctor validate
	proctor run --instances 4
	;;
environment)
	proctor validate -c examples/environment/proctor/proctor.yaml
	proctor run -c examples/environment/proctor/proctor.yaml --instances 1 --report "$out/environment-report.json"
	proctor run -c examples/environment/proctor/proctor.yaml --instances 2 --report "$out/environment-report-instances.json"
	;;
environment-left)
	all=$(docker ps -a --format '{{.Label "com.docker.compose.project"}} {{.Names}}')
	left=$(printf '%s\n' "$all" | grep '^env-example-' || true)
	if [ -n "$left" ]; then
		printf '%s\n' "$left"
		echo "check-examples: the example's down left these containers behind."
		exit 1
	fi
	;;
drivers)
	for suite in proctor failures refused; do
		proctor validate -c "examples/drivers/$suite/proctor.yaml"
	done
	proctor run -c examples/drivers/proctor/proctor.yaml --report "$out/drivers-report.json"
	got=$(jq -c '[.drivers[] | [.name, ((.proofs // []) | map([.name, .status]))]] | sort' "$out/drivers-report.json")
	want='[["auth",[["not_a_sim","unproven"]]],["box",[["observe_files","proven"],["sandbox","proven"],["processes","proven"]]],["cassandra",[["read_only","proven"]]],["desktop",[["wrapper","proven"],["helper","proven"]]],["here",[["observe_files","proven"],["sandbox","unproven"],["processes","proven"]]],["idp",[["sim_file","proven"]]],["mariadb",[["read_only","proven"]]],["mongo",[["read_only","proven"]]],["mq",[["scoped_permissions","proven"],["monitoring_user","proven"]]],["mysql",[["read_only","proven"]]],["nested",[["observe_files","proven"],["sandbox","unproven"]]],["notes",[["not_a_sim","unproven"]]],["notes_sim",[["sim_file","proven"]]],["redis",[["read_only","proven"]]],["sentinel",[["read_only","proven"]]],["sms",[["rooted_reads","proven"]]],["sms_api",[["not_a_sim","proven"]]],["sqlite",[["read_only","proven"]]],["writer",[["observe_files","proven"],["sandbox","unproven"]]]]'
	if [ "$got" != "$want" ]; then
		echo "check-examples: the drivers' proofs were $got, not $want."
		exit 1
	fi
	;;
failures)
	code=0
	proctor run -c examples/drivers/failures/proctor.yaml --report "$out/failures-report.json" || code=$?
	says='{"FAIL-MYS":"timeout of 1s","FAIL-MAR":"error 1969, .*timeout of 1s","FAIL-MON":"Regular expression is invalid","FAIL-CAS":"give text; nothing was read","FAIL-SQL":"sqlite_master.*SQLITE-03","FAIL-RED":"NOPERM.*Grant it \\+subscribe","FAIL-RMQ":"PRECONDITION_FAILED.*2000000.*1048576","FAIL-OID":"FAKE-02: user .carol. is not in the sim","FAIL-DSK":"no window on the display matches window gone","FAIL-CUS":"line 1 has the key .colour..*FAKE-04","FAIL-GRP":"Slow/Wait: no answer before the step.s deadline"}'
	got=$(jq -c --argjson says "$says" '[.scenarios[] | .id as $id | first(.steps[] | select(.result == "ERROR")) as $s | [$id, .result, .cause, $s.id, ($s.message | test($says[$id]))]]' "$out/failures-report.json")
	want='[["FAIL-MYS","ERROR","timeout","sleep",true],["FAIL-MAR","ERROR","timeout","sleep",true],["FAIL-MON","ERROR","query_error","bad-regex",true],["FAIL-CAS","ERROR","invalid_request","wrong-type",true],["FAIL-SQL","ERROR","query_error","schema",true],["FAIL-RED","ERROR","query_error","listen",true],["FAIL-RMQ","ERROR","query_error","publish",true],["FAIL-OID","ERROR","invalid_request","login",true],["FAIL-DSK","ERROR","query_error","read",true],["FAIL-CUS","ERROR","unreadable_response","recorded",true],["FAIL-GRP","ERROR","timeout","wait",true]]'
	if [ "$code" != 2 ] || [ "$got" != "$want" ]; then
		echo "check-examples: the failures suite exited $code, not 2, or its scenarios ended $got, not $want."
		exit 1
	fi
	;;
refused)
	code=0
	proctor run -c examples/drivers/refused/proctor.yaml --report "$out/refused-report.json" || code=$?
	got=$(jq -c '[.drivers[] | [.name, [.proofs[] | [.name, .status]]]] | sort' "$out/refused-report.json")
	want='[["cassandra",[["read_only","failed"]]],["mariadb",[["read_only","failed"]]],["mongo",[["read_only","failed"]]],["mq",[["scoped_permissions","failed"],["monitoring_user","proven"]]],["mysql",[["read_only","failed"]]],["postgres",[["read_only","failed"],["read_only","failed"],["read_only","failed"]]],["redis",[["read_only","unproven"]]]]'
	why=$(jq -c '[.drivers[] | select(.name == "postgres") | .proofs[].detail] | map(test("holds INSERT on"), test("row-level security on public.users can hide rows"), test("SECURITY DEFINER function user_count")) | [.[0] or .[3] or .[6], .[1] or .[4] or .[7], .[2] or .[5] or .[8]]' "$out/refused-report.json")
	if [ "$code" != 4 ] || [ "$got" != "$want" ] || [ "$why" != "[true,true,true]" ]; then
		echo "check-examples: the refused suite exited $code, not 4, its proofs were $got, not $want, or PostgreSQL's reasons (writes, hidden rows, function) were found $why."
		exit 1
	fi
	;;
sandbox)
	image=$(docker image inspect --format '{{.Id}}' app:tested)
	first="$out/sandbox-first"
	second="$out/sandbox-second"
	rm -rf "$first" "$second"
	mkdir -p "$first" "$second"
	cd "$first"
	got=$(TMPDIR="$second" proctor-sandbox --image "$image" --rw "$first" --rw "$second" -- printenv TMPDIR)
	if [ "$got" != "$first" ]; then
		echo "check-examples: proctor-sandbox gave the program TMPDIR $got, not the first --rw folder $first"
		exit 1
	fi
	TMPDIR="$second" proctor-sandbox --image "$image" --rw "$first" --rw "$second" -- sh -c "echo kept >\"\$TMPDIR/marker\""
	test "$(cat "$first/marker")" = kept
	cd "$out"
	work="$out/sandbox-tmpfs"
	rm -rf "$work"
	mkdir -p "$work"
	cd "$work"
	if proctor-sandbox --image "$image" --rw "$work" --tmpfs /data:64k -- sh -c 'cat /dev/zero > /data/fill' 2> "$work/err"; then
		echo "check-examples: filling a 64k --tmpfs folder succeeded"
		exit 1
	fi
	if ! grep -q "No space left on device" "$work/err"; then
		echo "check-examples: filling a 64k --tmpfs folder didn't fail with ENOSPC: $(cat "$work/err")"
		exit 1
	fi
	used=$(proctor-sandbox --image "$image" --rw "$work" --tmpfs /data:64k -- sh -c 'cat /dev/zero > /data/fill 2>/dev/null; wc -c < /data/fill')
	test "$used" -le 65536
	;;
github)
	image=$(docker image inspect --format '{{.Id}}' app:tested)
	docker tag "$image" proctor-verify-app:tested
	export APP_IMAGE=proctor-verify-app:tested APP_BUILT_DIGEST="$image"
	proctor validate -c examples/github/proctor/proctor.yaml
	proctor run -c examples/github/proctor/proctor.yaml --report "$out/reference-report.json"
	;;
*)
	usage
	;;
esac
