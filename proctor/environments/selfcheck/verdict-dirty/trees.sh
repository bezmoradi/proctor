#!/bin/sh
set -u
fixture=proctor/environments/selfcheck/verdict-dirty/proctor
tmp=$(mktemp -d) || exit 9
trap 'rm -rf "$tmp"' EXIT
mkdir "$tmp/base" "$tmp/objects" && cp -R "$fixture" "$tmp/base/" || exit 9
cat >"$tmp/lfs" <<'LFS'
#!/bin/sh
objects=$(dirname "$0")/objects
content=$(mktemp) || exit 1
trap 'rm -f "$content"' EXIT
cat >"$content"
case $1 in
smudge) cat "$objects/$(sed -n 's/^oid sha256://p' "$content")" ;;
clean)
	if head -n 1 "$content" | grep -q '^version https://git-lfs'; then
		cat "$content"
		exit
	fi
	sum=$(openssl dgst -sha256 -r "$content" | cut -d' ' -f1)
	cp "$content" "$objects/$sum"
	printf 'version https://git-lfs.github.com/spec/v1\noid sha256:%s\nsize %s\n' "$sum" "$(wc -c <"$content" | tr -d ' ')"
	;;
esac
LFS
chmod +x "$tmp/lfs"
export GIT_CONFIG_GLOBAL="$tmp/gitconfig"
git config --global user.name selfcheck
git config --global user.email selfcheck@example.invalid
git config --global commit.gpgsign false
git config --global filter.lfs.clean "'$tmp/lfs' clean"
git config --global filter.lfs.smudge "'$tmp/lfs' smudge"
git config --global filter.lfs.required true

commit() { git add -A && git commit -qm "$1" || exit 9; }
large_file() {
	echo '*.bin filter=lfs' >.gitattributes
	echo large >a.bin
	commit large
	touch -t 200001010000 a.bin
}

cd "$tmp/base" && git init -q && echo one >app.txt && commit fixture
for name in "$@"; do
	git clone -q "$tmp/base" "$tmp/$name" && cd "$tmp/$name" || exit 9
	set --
	case $name in
	clean) ;;
	ignored)
		echo '*.log' >.gitignore
		commit ignore
		echo x >a.log
		;;
	skip-worktree | assume-unchanged)
		git update-index "--$name" app.txt
		echo two >app.txt
		;;
	deleted)
		git update-index --skip-worktree app.txt
		rm app.txt
		;;
	sparse)
		mkdir other
		echo x >other/f
		commit other
		git sparse-checkout set --cone --sparse-index proctor
		;;
	exclude)
		echo extra.txt >>.git/info/exclude
		echo x >extra.txt
		;;
	filemode)
		git config core.fileMode false
		chmod +x app.txt
		;;
	filter)
		git config filter.hide.clean 'echo one'
		echo 'app.txt filter=hide' >.git/info/attributes
		echo two >app.txt
		git add app.txt
		;;
	lfs-touched) large_file ;;
	lfs-changed)
		large_file
		echo LARGE >a.bin
		;;
	lfs-staged)
		large_file
		echo LARGE >a.bin
		git add a.bin
		;;
	ignore-hides-itself)
		mkdir -p src/x
		echo '*' >src/x/.gitignore
		echo x >src/x/added.go
		;;
	ignore-lists-itself)
		mkdir src
		printf '.gitignore\nextra.txt\n' >src/.gitignore
		echo x >src/extra.txt
		;;
	ignore-in-ignored-folder)
		echo /cache/ >.gitignore
		commit ignore
		mkdir -p cache/deeper
		echo '*' >cache/.gitignore
		echo '*' >cache/deeper/.gitignore
		;;
	excludes-committed-file)
		echo '.venv/' >local.ignore
		commit rules
		git config core.excludesFile local.ignore
		mkdir .venv
		echo '*' >.venv/.gitignore
		echo x >.venv/added
		;;
	excludes-nested-ignore)
		mkdir src
		echo '.venv/' >src/.gitignore
		commit rules
		git config core.excludesFile src/.gitignore
		mkdir .venv
		echo '*' >.venv/.gitignore
		echo x >.venv/added
		;;
	submodule | submodule-elsewhere)
		git -c protocol.file.allow=always submodule --quiet add "$tmp/base" sub
		commit submodule
		if [ "$name" = submodule-elsewhere ]; then
			git clone -q "$tmp/base" "$tmp/elsewhere" || exit 9
			git -C sub config core.worktree "$tmp/elsewhere"
			echo x >sub/added
		fi
		;;
	linked-folder)
		mkdir src
		echo x >src/a
		git add src/a
		echo src >.gitignore
		commit folder
		git update-index --skip-worktree src/a
		mv src "$tmp/moved"
		ln -s "$tmp/moved" src
		;;
	decomposed-name)
		git config core.precomposeUnicode false
		echo x >"$(printf 'e\314\201.txt')"
		commit name
		;;
	unreadable-head)
		echo two >app.txt
		git rev-parse HEAD >.git/info/grafts
		;;
	edited) echo 'echo two >app.txt' >.git/during ;;
	undone) echo 'echo two >app.txt; echo one >app.txt' >.git/during ;;
	committed) echo 'git -c user.name=selfcheck -c user.email=selfcheck@example.invalid -c commit.gpgsign=false commit -q --allow-empty -m during' >.git/during ;;
	ignored-output)
		echo '*.log' >.gitignore
		commit ignore
		echo 'echo x >during.log' >.git/during
		;;
	up-to-down)
		echo 'echo x >state.txt' >.git/up
		echo 'rm state.txt' >.git/down
		;;
	two-instances)
		echo '  instances: { max: 2 }' >>proctor/proctor.yaml
		sed 's/A-001/B-001/' proctor/s.yaml >proctor/t.yaml
		echo '  - { id: t, path: t.yaml }' >>proctor/manifest.yaml
		commit instances
		echo ': >.git/began' >.git/during
		cat >.git/up <<'U'
if [ "$PROCTOR_INSTANCE" = 2 ]; then
	n=0
	until [ -e .git/began ] || [ "$n" -ge 100 ]; do
		n=$((n + 1))
		sleep 0.1
	done
	echo two >app.txt
fi
U
		set -- --instances 2
		;;
	reused)
		proctor env up >"$tmp/$name.up" || exit 9
		echo 'echo two >app.txt' >.git/during
		set -- --reuse-instance 1
		;;
	*) exit 9 ;;
	esac
	echo "$name: git status shows $(GIT_OPTIONAL_LOCKS=0 git status --porcelain 2>/dev/null | wc -l | tr -d ' ')"
	proctor run --no-progress --report "$tmp/$name.json" "$@" >"$tmp/$name.out" 2>"$tmp/$name.err"
	code=$?
	sed -E "s/[0-9a-f]{40}/COMMIT/g; s/^/$name: /" "$tmp/$name.err" >&2
	echo "  run exit $code"
	proctor report verdict "$tmp/$name.json" --mode local --allow-unproven sandbox >"$tmp/$name.verdict"
	echo "  verdict exit $?"
	[ "$name" != reused ] || proctor env down >"$tmp/$name.down" || exit 9
	cd "$tmp" && rm -rf "${tmp:?}/$name"
done
