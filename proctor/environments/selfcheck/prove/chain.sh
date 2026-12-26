#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project chain
{
	echo 'func Chain(x []int, n int) int {'
	echo '	if len(x) < 2 {'
	echo '		return 0'
	echo '	}'
	for n in $(seq 40); do
		printf '\tif n > %s {\n\t\tx[1] = %s\n\t}\n' "$n" "$n"
	done
	echo '	return x[0]'
	echo '}'
} | code
rules <<'Y'
  - { id: CHAIN-1, name: forty writes behind forty branches leave the first item, function: calc.Chain, ensures: ["len(x) < 2 || result == x[0]"] }
  - { id: CHAIN-2, name: the last of the forty branches is not taken, function: calc.Chain, requires: ["len(x) == 2", "n == 40"], ensures: ["after(x)[1] == 40"] }
Y
prove
