#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/languages/lib.sh
language outcomes
more more 2
one_rule more
prove
more more 1
try() {
	printf '%s\n' "$1" >answers/more-outcomes.json
	prove | sed -n 2p
}
try '{"outcomes": []}'
try '{"outcomes": 5}'
try '{"results": []}'
fill() { python3 -c 'import sys; print("{\"outcomes\": [" + ", ".join([sys.argv[1]] * 256) + "]}")' "$1"; }
try "$(fill '{}')"
try "$(fill '{"values": ["256"]}')"
try "$(fill '{"values": ["one"]}')"
try "$(fill '{"values": ["1"], "panic": "x"}')"
try "$(fill '{"values": ["1"], "memories": [["1"]]}')"
try "$(fill '{"values": ["1"], "turns": [{"loop": 0}]}')"
try "$(fill '{"panic": ""}')"
