#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project bytes
{
	printf 'const long = "%s"\n\n' "$(printf 'word %.0s' 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 19 20 21 22 23 24 25 26 27 28 29 30)"
	cat <<'G'
type part struct {
	Kind string
	Body []byte
}

func Body() part { return part{Kind: "text", Body: []byte(long)} }
G
} | code
rules <<'Y'
  - { id: BODY-1, name: a long text as bytes, function: calc.Body, ensures: ["len(result.Body) == 150 && result.Body[149] == 32"] }
  - { id: BODY-2, name: a long text as bytes and one more, function: calc.Body, ensures: ["len(result.Body) == 151"] }
Y
prove
