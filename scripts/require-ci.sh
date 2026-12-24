#!/usr/bin/env bash
set -euo pipefail

usage() {
	echo "usage: scripts/require-ci.sh OWNER/REPO COMMIT" >&2
	echo "  waits until CI (ci.yml) has run on main's push of COMMIT, and fails unless it passed; needs gh and GH_TOKEN" >&2
	exit 2
}

[ $# -eq 2 ] || usage
repo=$1
commit=$2
[[ $commit =~ ^[0-9a-f]{40}$ ]] || { echo "require-ci: $commit isn't a full commit SHA" >&2; usage; }
appear=300
finish=3600
pause=20

while :; do
	run=$(gh api "repos/$repo/actions/workflows/ci.yml/runs?head_sha=$commit&event=push&branch=main&per_page=1" --jq '.workflow_runs[0] // empty | "\(.status) \(.conclusion // "none") \(.html_url)"')
	if [ -z "$run" ]; then
		if [ "$SECONDS" -ge "$appear" ]; then
			echo "::error title=No CI run::CI never ran on main's push of $commit, so nothing shows that it passed. Tag a commit whose push to main CI ran on."
			exit 1
		fi
	else
		read -r status conclusion url <<<"$run"
		if [ "$status" = completed ]; then
			if [ "$conclusion" = success ]; then
				echo "CI passed on $commit: $url"
				exit 0
			fi
			echo "::error title=CI didn't pass::CI ended as $conclusion on $commit: $url. Run its failed jobs again if the failure wasn't the commit's, then this release; else release a commit it passes on."
			exit 1
		fi
		if [ "$SECONDS" -ge "$finish" ]; then
			echo "::error title=CI didn't finish::CI is still $status on $commit after $((finish / 60)) minutes: $url."
			exit 1
		fi
		echo "CI is $status on $commit; waiting."
	fi
	sleep "$pause"
done
