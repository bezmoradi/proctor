#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/reported-runs/growing.sh

suite unready 2 1 36
mkdir "$tmp/site"
echo ready >"$tmp/site/up"
python3 -I -u -c 'import functools, http.server, sys
handler = functools.partial(http.server.SimpleHTTPRequestHandler, directory=sys.argv[1])
server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), handler)
print(server.server_port)
server.serve_forever()' "$tmp/site" >"$tmp/port" 2>"$tmp/site.log" &
site=$!
trap 'kill "$site"; rm -rf "$tmp"' EXIT
tries=0
until [ -s "$tmp/port" ]; do
	tries=$((tries + 1))
	[ "$tries" -le 100 ] || { cat "$tmp/site.log"; exit 9; }
	sleep 0.1
done

python3 -I -c 'import sys
path = "proctor/proctor.yaml"
text = open(path).read().replace("drivers: { ", "drivers: { http: { official: http }, ")
open(path, "w").write(text + "identities: { anonymous: { type: none } }\n")
path = "proctor/specs/first.yaml"
page = "{ id: page, do: http.request, identity: anonymous, with: { method: GET, path: /up }, expect: { equal: { $.status: 200, $.body_text: \"ready\\n\" } } }"
text = open(path).read().rstrip()
assert text.endswith("] }]")
open(path, "w").write(text[:-4] + ", " + page + "] }]\n")'
cat >proctor/env/up.sh <<S
#!/bin/sh
port=$(cat "$tmp/port")
[ "\$PROCTOR_INSTANCE" = 1 ] || port=1
printf 'environment: here\ndrivers: { http: { base_url: "http://127.0.0.1:%s", user_agent: selfcheck, ready_path: /up } }\n' "\$port" >"\$PROCTOR_INSTANCE_DIR/binding.yaml"
S
commit unready

kept up 2
proctor run --ready-timeout 2s --report "$tmp/unready.json" >"$tmp/unready.txt" 2>&1 &
run=$!
chosen unready
kept down 2
wait "$run"
echo $? >"$tmp/unready.exit"
told unready | sed -E 's/(not ready after 2s).*/\1/'
counted unready
echo "lines of scenarios that didn't run: $(grep -c NOT_RUN "$tmp/unready.txt")"
grep -oE '^\[instance [0-9]+\] \[[0-9]+/[0-9]+\]' "$tmp/unready.txt" | tail -n 1
