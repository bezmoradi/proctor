#!/bin/sh
cd "$(dirname -- "$0")/.." || exit 1
proctor=${1:-proctor}
tmp=$(mktemp -d "${TMPDIR:-/tmp}/check-docs.XXXXXX") || exit 1
trap 'rm -rf "$tmp"' EXIT
LC_ALL=C
export LC_ALL

features_doc=docs/reference/features.md
features_go=internal/commands/features.go
rules_doc=docs/reference/rules.md
reports_doc=docs/reference/reports.md
id_re='^[A-Z][A-Z0-9]+-[0-9][0-9]$'
not_rules='K8S-01'
rules_no_message_names='HTTP-15 INT-16 TBL-08 TIME-08'

first_cells() {
	awk -v section="$2" -v header="$3" '
		/^#/ { insec = (section == "" || $0 == section); intab = 0; next }
		/^\|/ {
			split($0, c, "|")
			cell = c[2]
			gsub(/^[ \t]+|[ \t]+$/, "", cell)
			if (!intab) { if (insec && cell == header) intab = 1; next }
			if (cell ~ /^:?-+:?$/) next
			print FNR "\t" cell
			next
		}
		{ intab = 0 }
	' "$1"
}

ticked() {
	awk -F'\t' '{
		s = $2
		while (match(s, /`[^`]+`/)) {
			print substr(s, RSTART + 1, RLENGTH - 2) "\t" $1
			s = substr(s, RSTART + RLENGTH)
		}
	}'
}

listed() {
	git -c core.quotePath=false ls-files --cached --others --exclude-standard -- "$@" | while IFS= read -r f; do
		[ -f "$f" ] && printf '%s\n' "$f"
	done
}

ids_awk='{
	line = $0
	gsub(/[^A-Za-z0-9_-]/, " ", line)
	n = split(line, w, " ")
	for (i = 1; i <= n; i++) if (w[i] ~ re) print w[i] "\t" FILENAME ":" FNR
}'

first_of() {
	sort -t "$(printf '\t')" -k1,1 -s "$1" | awk -F'\t' '$1 != last { print; last = $1 }'
}

only_left() {
	cut -f1 "$1" | sort -u >"$tmp/a"
	cut -f1 "$2" | sort -u >"$tmp/b"
	comm -23 "$tmp/a" "$tmp/b"
}

where() {
	awk -F'\t' -v k="$2" '$1 == k { print $2; exit }' "$1"
}

order() {
	awk -F'\t' -v file="$1" -v what="$2" '
		NR > 1 && $1 <= last { printf "%s:%s: %s %s is out of byte order or repeated: it comes after %s\n", file, $2, what, $1, last }
		{ last = $1 }
	'
}

: >"$tmp/problems"

program=$(command -v -- "$proctor") || program="$proctor, which isn't there"
version=$("$proctor" version 2>"$tmp/version.err") || version="none: $(cat "$tmp/version.err")"
printf 'scripts/check-docs.sh asks %s, version %s\n' "$program" "$version"

if ! "$proctor" version --features >"$tmp/built" 2>"$tmp/built.err"; then
	printf '%s version --features failed: %s\n' "$proctor" "$(cat "$tmp/built.err")" >>"$tmp/problems"
fi
[ -s "$tmp/built" ] || echo "proctor version --features listed no features" >>"$tmp/problems"
awk '{ print $1 "\t-" }' "$tmp/built" >"$tmp/built.t"

first_cells "$features_doc" "" Feature | ticked >"$tmp/fdoc"
[ -s "$tmp/fdoc" ] || echo "$features_doc: no table with a Feature column found" >>"$tmp/problems"
order "$features_doc" feature <"$tmp/fdoc" >>"$tmp/problems"

awk '
	/^var features = \[\]feature\{/ { on = 1; next }
	on && /^\}/ { exit }
	on && match($0, /"[^"]*"/) { print substr($0, RSTART + 1, RLENGTH - 2) "\t" FNR }
' "$features_go" >"$tmp/fgo"
[ -s "$tmp/fgo" ] || echo "$features_go: no features list found" >>"$tmp/problems"
order "$features_go" feature <"$tmp/fgo" >>"$tmp/problems"

if [ -s "$tmp/built" ]; then
	only_left "$tmp/built.t" "$tmp/fdoc" | while IFS= read -r f; do
		printf '%s: no row for feature %s, which proctor version --features lists; add one in byte order\n' "$features_doc" "$f"
	done >>"$tmp/problems"
	only_left "$tmp/fdoc" "$tmp/built.t" | while IFS= read -r f; do
		printf '%s:%s: feature %s isn'\''t in proctor version --features; add it to %s or remove the row\n' "$features_doc" "$(where "$tmp/fdoc" "$f")" "$f" "$features_go"
	done >>"$tmp/problems"
fi

tag_features() {
	git show "$1:$features_go" 2>/dev/null | awk '
		/^var features = \[\]/ { on = 1; next }
		on && /^\}/ { exit }
		on && match($0, /"[^"]*"/) { print substr($0, RSTART + 1, RLENGTH - 2) }
	'
}

git tag -l 'v*' | grep -E '^v[0-9]+\.[0-9]+\.[0-9]+$' | sed 's/^v//' | sort -t. -k1,1n -k2,2n -k3,3n >"$tmp/tags"
: >"$tmp/first"
while IFS= read -r v; do
	tag_features "v$v" | awk -v v="$v" '{ print $0 "\t" v }' >>"$tmp/first"
done <"$tmp/tags"
newest=$(tail -n 1 "$tmp/tags")
awk -F'\t' '!seen[$1]++' "$tmp/first" >"$tmp/first.once"
awk '
	/^var features = \[\]feature\{/ { on = 1; next }
	on && /^\}/ { exit }
	on && match($0, /"[^"]*", "[^"]*"/) {
		split(substr($0, RSTART, RLENGTH), p, "\"")
		print p[2] "\t" p[4] "\t" FNR
	}
' "$features_go" | awk -F'\t' -v file="$features_go" -v newest="$newest" -v tagged="$tmp/first.once" '
	BEGIN { while ((getline line <tagged) > 0) { split(line, t, "\t"); first[t[1]] = t[2] } }
	function above(a, b,  x, y, i) {
		split(a, x, "."); split(b, y, ".")
		for (i = 1; i <= 3; i++) if (x[i] + 0 != y[i] + 0) return x[i] + 0 > y[i] + 0
		return 0
	}
	$2 !~ /^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$/ {
		printf "%s:%s: feature %s has release %s; give the release that brought it, MAJOR.MINOR.PATCH\n", file, $3, $1, $2
		next
	}
	($1 in first) && $2 != first[$1] {
		printf "%s:%s: feature %s has release %s, but v%s is the first release tag that lists it; give %s\n", file, $3, $1, $2, first[$1], first[$1]
		next
	}
	!($1 in first) && newest != "" && !above($2, newest) {
		printf "%s:%s: feature %s has release %s, but no release tag lists it, so it comes in a release after %s; give that release\n", file, $3, $1, $2, newest
	}
' >>"$tmp/problems"

listed 'internal/*.go' 'drivers/*.go' 'simulators/*.go' 'protocol/*.go' 'cmd/*.go' | grep -v '^protocol/cmd/' >"$tmp/go-files"
[ -s "$tmp/go-files" ] || echo "scripts/check-docs.sh: git lists no Go files" >>"$tmp/problems"
tr '\n' '\0' <"$tmp/go-files" | xargs -0 awk -v re="$id_re" "$ids_awk" >"$tmp/code-ids.all"
first_of "$tmp/code-ids.all" >"$tmp/code-ids"

first_cells "$rules_doc" "" Rule | awk -F'\t' -v re="$id_re" -v file="$rules_doc" '{
	line = $1
	rest = $2
	gsub(/[ \t]+to[ \t]+/, "~", rest)
	gsub(/[^A-Za-z0-9_~-]/, " ", rest)
	n = split(rest, w, " ")
	for (i = 1; i <= n; i++) {
		if (index(w[i], "~")) {
			split(w[i], r, "~")
			p1 = r[1]; sub(/-[0-9]+$/, "", p1)
			p2 = r[2]; sub(/-[0-9]+$/, "", p2)
			a = r[1]; sub(/^.*-/, "", a)
			b = r[2]; sub(/^.*-/, "", b)
			if (r[1] !~ re || r[2] !~ re || p1 != p2 || a + 0 > b + 0) {
				printf "BAD\t%s:%s: the range %s to %s can'\''t be read; write it as XX-01 to XX-03\n", file, line, r[1], r[2]
				continue
			}
			for (k = a + 0; k <= b + 0; k++) printf "%s-%02d\t%s\n", p1, k, line
		} else if (w[i] ~ re) {
			print w[i] "\t" line
		}
	}
}' >"$tmp/rule-rows"
awk -F'\t' '$1 == "BAD" { print $2 }' "$tmp/rule-rows" >>"$tmp/problems"
awk -F'\t' '$1 != "BAD"' "$tmp/rule-rows" >"$tmp/rules"
[ -s "$tmp/rules" ] || echo "$rules_doc: no table with a Rule column found" >>"$tmp/problems"
sort -t "$(printf '\t')" -k1,1 -s "$tmp/rules" | awk -F'\t' -v file="$rules_doc" '
	$1 == last { printf "%s:%s: rule %s has a second row (the first is line %s)\n", file, $2, $1, lastline }
	{ if ($1 != last) lastline = $2; last = $1 }
' >>"$tmp/problems"

only_left "$tmp/code-ids" "$tmp/rules" | while IFS= read -r id; do
	printf '%s: no row for rule %s, which the code names (%s); add one\n' "$rules_doc" "$id" "$(where "$tmp/code-ids" "$id")"
done >>"$tmp/problems"
for id in $rules_no_message_names; do
	if [ -z "$(where "$tmp/rules" "$id")" ]; then
		printf 'scripts/check-docs.sh: rules_no_message_names lists %s, which %s has no row for; remove it from the list\n' "$id" "$rules_doc"
	elif [ -n "$(where "$tmp/code-ids" "$id")" ]; then
		printf 'scripts/check-docs.sh: rules_no_message_names lists %s, which the code now names (%s); remove it from the list\n' "$id" "$(where "$tmp/code-ids" "$id")"
	else
		printf '%s\t-\n' "$id"
	fi
done >"$tmp/unnamed.all"
awk -F'\t' 'NF == 1' "$tmp/unnamed.all" >>"$tmp/problems"
awk -F'\t' 'NF == 2' "$tmp/unnamed.all" | cat "$tmp/code-ids" - >"$tmp/code-ids.known"
only_left "$tmp/rules" "$tmp/code-ids.known" | while IFS= read -r id; do
	printf '%s:%s: rule %s appears in no Go code under internal/, drivers/, simulators/, protocol/ or cmd/; remove the row, or make the code name it\n' "$rules_doc" "$(where "$tmp/rules" "$id")" "$id"
done >>"$tmp/problems"

listed '*.md' | tr '\n' '\0' | xargs -0 awk -v re="$id_re" "$ids_awk" >"$tmp/doc-ids.all"
cut -f1 "$tmp/rules" >"$tmp/known"
for id in $not_rules; do
	echo "$id" >>"$tmp/known"
	awk -F'\t' -v k="$id" '$1 == k { found = 1 } END { exit !found }' "$tmp/doc-ids.all" ||
		printf 'scripts/check-docs.sh: not_rules lists %s, which no Markdown file names any more; remove it from the list\n' "$id" >>"$tmp/problems"
done
sort -u "$tmp/known" -o "$tmp/known"
sort -t "$(printf '\t')" -k1,1 "$tmp/doc-ids.all" | join -t "$(printf '\t')" -v 1 - "$tmp/known" | sort -t "$(printf '\t')" -k2,2 | while IFS="$(printf '\t')" read -r id at; do
	printf '%s: names rule %s, which %s doesn'\''t list\n' "$at" "$id" "$rules_doc"
done >>"$tmp/problems"

reasons_from_code() {
	prefix=$1
	shift
	listed "$@" | tr '\n' '\0' | xargs -0 awk -v prefix="$prefix" '
		$0 ~ "^[ \t]*" prefix "[A-Z][A-Za-z0-9]*[ \t]*=[ \t]*\"[a-z0-9_]+\"" {
			match($0, /"[a-z0-9_]+"/)
			print substr($0, RSTART + 1, RLENGTH - 2) "\t" FILENAME ":" FNR
		}
	' | sort -t "$(printf '\t')" -k1,1 -s | awk -F'\t' '$1 != last { print; last = $1 }'
}

check_reasons() {
	prefix=$1
	section=$2
	header=$3
	shift 3
	reasons_from_code "$prefix" "$@" >"$tmp/r-code"
	first_cells "$reports_doc" "$section" "$header" | ticked >"$tmp/r-doc"
	[ -s "$tmp/r-code" ] || printf 'scripts/check-docs.sh: found no %s constants in %s\n' "$prefix" "$*" >>"$tmp/problems"
	[ -s "$tmp/r-doc" ] || printf '%s: no %s table under "%s"\n' "$reports_doc" "$header" "$section" >>"$tmp/problems"
	only_left "$tmp/r-code" "$tmp/r-doc" | while IFS= read -r r; do
		printf '%s: the table under "%s" has no row for %s, which the code defines (%s); add one\n' "$reports_doc" "$section" "$r" "$(where "$tmp/r-code" "$r")"
	done >>"$tmp/problems"
	only_left "$tmp/r-doc" "$tmp/r-code" | while IFS= read -r r; do
		printf '%s:%s: %s isn'\''t a %s constant in %s; remove it from the table under "%s", or define it\n' "$reports_doc" "$(where "$tmp/r-doc" "$r")" "$r" "$prefix" "$*" "$section"
	done >>"$tmp/problems"
}

check_reasons Reason '## Results and reasons' Reason 'internal/*.go' 'cmd/*.go'
check_reasons Help '## Passes that relied on sampling' Reason 'internal/runner/*.go'
check_reasons Cause '## Causes' Cause 'protocol/*.go' 'internal/*.go' 'cmd/*.go' ':(exclude)protocol/cmd' ':(exclude)internal/runner/identitycheck.go'
check_reasons Cause '#### Identity check' Cause 'internal/runner/identitycheck.go'

official_go=internal/model/model.go
awk '
	/^var OfficialDrivers = \[\]string\{/ {
		s = $0
		while (match(s, /"[^"]+"/)) {
			print substr(s, RSTART + 1, RLENGTH - 2)
			s = substr(s, RSTART + RLENGTH)
		}
	}
' "$official_go" | sort >"$tmp/official-go"
[ -s "$tmp/official-go" ] || echo "$official_go: no OfficialDrivers list found" >>"$tmp/problems"
listed 'drivers/*/go.mod' | awk -F/ 'NF == 3 { print $2 }' | sort -u >"$tmp/official-dirs"
[ -s "$tmp/official-dirs" ] || echo "scripts/check-docs.sh: git lists no drivers/<name>/go.mod" >>"$tmp/problems"
comm -23 "$tmp/official-go" "$tmp/official-dirs" | while IFS= read -r d; do
	printf '%s: OfficialDrivers names %s, but there is no drivers/%s/go.mod; add the driver or remove the name\n' "$official_go" "$d" "$d"
done >>"$tmp/problems"
comm -13 "$tmp/official-go" "$tmp/official-dirs" | while IFS= read -r d; do
	printf '%s: drivers/%s is a driver module, but OfficialDrivers doesn'\''t name %s; add it in byte order, or remove the folder\n' "$official_go" "$d" "$d"
done >>"$tmp/problems"

listed README.md docs agent-plugin examples | grep -E '\.md$' | grep -vx 'docs/guides/upgrading.md' | while IFS= read -r f; do
	awk -v file="$f" '
		/^[ \t]*```/ { block = !block; next }
		block && /^[ \t-]*(requires: *\{ *)?(proctor|version|PROCTOR_SERIES): *"?[0-9]+\.[0-9]/ {
			printf "%s:%s: a block a reader copies names a release series, which is wrong for the next one; write <series> instead\n", file, FNR
		}
	' "$f"
done >>"$tmp/problems"

if [ -s "$tmp/problems" ]; then
	cat "$tmp/problems"
	n=$(wc -l <"$tmp/problems" | tr -d ' ')
	echo "scripts/check-docs.sh: $n differences between the docs and the code"
	exit 1
fi
printf 'Docs: %s features, %s rule IDs, %s result reasons and %s causes match the code, and %s official drivers match drivers/.\n' \
	"$(wc -l <"$tmp/fdoc" | tr -d ' ')" "$(cut -f1 "$tmp/rules" | sort -u | wc -l | tr -d ' ')" \
	"$(first_cells "$reports_doc" '## Results and reasons' Reason | ticked | wc -l | tr -d ' ')" \
	"$( (first_cells "$reports_doc" '## Causes' Cause; first_cells "$reports_doc" '#### Identity check' Cause) | ticked | wc -l | tr -d ' ')" \
	"$(wc -l <"$tmp/official-go" | tr -d ' ')"
