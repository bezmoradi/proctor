#!/bin/sh
d=$(mktemp -d) || exit 9
cd "$d" || exit 9
git init -q || exit 9
proctor init --base-url http://127.0.0.1:1 >/dev/null || exit 9
cat >>proctor/specs/health.yaml <<'SPEC'
    cleanup:
      - id: tidy
        do: http.request
        identity: anonymous
        with: { method: GET, path: /readyz }
        expect_one_of: []
SPEC
proctor validate
code=$?
rm -rf "$d"
exit "$code"
