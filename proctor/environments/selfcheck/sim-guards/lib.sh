#!/bin/sh
. proctor/environments/selfcheck/proof-guards/lib.sh
folder=proctor/environments/sims

base() {
	base=$tmp/base
	mkdir -p "$base/proctor/specs" "$base/$folder" || exit 9
	cd "$base" || exit 9
	printf 'project: sims\nmanifest: manifest.yaml\ndrivers:\n  vendor: { official: fake, policy: { mode: %s, file: environments/sims/%s } }\n' "$1" "$2" >proctor/proctor.yaml
	manifest
	printf 'scenarios:\n  - id: A-1\n    name: the vendor was asked once\n    steps:\n      - { id: asked, do: vendor.received, with: { where: { %s } }, expect: { equal: { $.count: 1 } } }\n' "$3" >proctor/specs/a.yaml
	cat >"$folder/$2"
}

insert() {
	sed "/$2/,\$d" "$folder/$1" >"$tmp/inserted" || exit 9
	cat >>"$tmp/inserted"
	sed -n "/$2/,\$p" "$folder/$1" >>"$tmp/inserted"
	mv "$tmp/inserted" "$folder/$1"
}

shown() {
	listed | sed -e '/^Weakenings/d' -e "s# *$folder/# #g" -e 's/, so .*//' -e 's/  */ /g'
}
