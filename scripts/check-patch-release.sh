#!/usr/bin/env bash
set -euo pipefail

usage() {
	echo "usage: scripts/check-patch-release.sh OWNER/REPO TAG" >&2
	echo "  TAG like v0.8.2 or v0.8.2-rc.1; run in a clone that has the repository's tags" >&2
	exit 2
}

[ $# -eq 2 ] || usage
repo=$1
tag=$2
[[ $tag =~ ^v([0-9]+)\.([0-9]+)\.([0-9]+)(-[0-9A-Za-z.-]+)?$ ]] || { echo "check-patch-release: $tag isn't a release tag" >&2; usage; }
major=${BASH_REMATCH[1]}
minor=${BASH_REMATCH[2]}
patch=$((10#${BASH_REMATCH[3]}))
series="$major.$minor"

if [ "$patch" -eq 0 ]; then
	echo "$tag starts series $series, which may hold breaking changes, so there is nothing to check."
	exit 0
fi

prev=
best=-1
while IFS= read -r t; do
	[[ $t =~ ^v$major\.$minor\.([0-9]+)$ ]] || continue
	n=$((10#${BASH_REMATCH[1]}))
	if [ "$n" -lt "$patch" ] && [ "$n" -gt "$best" ]; then
		best=$n
		prev=$t
	fi
done < <(git tag -l "v$series.*")

if [ -z "$prev" ]; then
	echo "::error title=No earlier release::$tag is a patch release, but no earlier release of series $series is tagged to compare it with; the first release of a series is v$series.0."
	exit 1
fi
if ! git merge-base --is-ancestor "$prev^{commit}" "$tag^{commit}"; then
	echo "::error title=Not after the earlier release::$tag doesn't follow $prev on main, so the changes between them are unknown. Tag a main commit that holds $prev."
	exit 1
fi

commits=$(git rev-list --first-parent "$prev..$tag")
if [ -z "$commits" ]; then
	echo "$tag holds no commit after $prev."
	exit 0
fi

echo "Pull requests merged after $prev up to $tag:"
failed=()
while IFS= read -r sha; do
	subject=$(git log -1 --format=%s "$sha")
	pr=$(gh api "repos/$repo/commits/$sha/pulls" --jq "first(.[] | select(.merge_commit_sha == \"$sha\")) | [.number, .user.login, any(.labels[]; .name == \"breaking\"), any(.labels[]; .name == \"not-breaking\"), .title] | @tsv")
	if [ -z "$pr" ]; then
		echo "  ${sha:0:12} $subject: no pull request"
		failed+=("commit ${sha:0:12} ($subject) came from no pull request")
		continue
	fi
	IFS=$'\t' read -r number author breaking notbreaking subject <<<"$pr"
	if [ "$breaking" = true ] && [ "$notbreaking" = true ]; then
		verdict="labelled both breaking and not-breaking"
	elif [ "$breaking" = true ]; then
		verdict="labelled breaking"
	elif [ "$notbreaking" = true ]; then
		echo "  #$number $subject: not-breaking"
		continue
	elif [ "$author" = 'dependabot[bot]' ]; then
		echo "  #$number $subject: Dependabot, not-breaking"
		continue
	else
		verdict="labelled neither breaking nor not-breaking"
	fi
	echo "  #$number $subject: $verdict"
	failed+=("#$number ($subject) is $verdict")
done <<<"$commits"

if [ ${#failed[@]} -eq 0 ]; then
	echo "Every pull request since $prev is labelled not-breaking, so $tag can be a patch release."
	exit 0
fi
for f in "${failed[@]}"; do
	echo "::error title=Not a patch::$f"
done
echo "$tag is a patch release, so every pull request merged since $prev must be labelled not-breaking; one with neither label, or both, isn't known to be safe. Correct a wrong label and re-run this job, or delete the tag and tag a main commit from before the first of these, or release a new series instead."
exit 1
