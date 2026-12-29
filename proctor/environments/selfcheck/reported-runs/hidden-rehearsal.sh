#!/bin/sh
tmp=$(mktemp -d) || exit 9
checks=$PWD/proctor/environments/selfcheck
. proctor/environments/selfcheck/reported-runs/hidden.sh
echo program >"$tmp/app"
printf '#!/bin/sh\nexec "$@"\n' >"$tmp/wrap.sh"
chmod +x "$tmp/wrap.sh"
sum=$(python3 -c 'import hashlib, sys; print(hashlib.sha256(open(sys.argv[1], "rb").read()).hexdigest())' "$tmp/app")
wrapped=", wrapper: [\"$tmp/wrap.sh\"]"
project hidden
echo "programs: { app: { path: \"$tmp/app\", built_sha256: $sum } }" >>"$tmp/binding"
mkdir .github
printf '* @owner\n' >.github/CODEOWNERS
{
	echo 'scenarios:'
	for form in $(forms); do
		echo "  - { id: SAYS-$form, name: n, $(step says "$form" 'equal: { $.exit_code: 0, $.stdout_text: other, $.stderr_text: other }') }"
		echo "  - { id: ERRS-$form, name: n, $(step errs "$form" 'equal: { $.exit_code: 0 }, contains: { $.stdout_text: logged }') }"
	done
} >proctor/specs/a.yaml
commit base
echo n >README
commit head
python3 -I "$checks/reported-runs/hidden.py" "$tmp" rehearsal
