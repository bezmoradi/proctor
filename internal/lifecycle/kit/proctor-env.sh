#!/bin/sh

proctor_kit_version() {
	printf '%s\n' '@VERSION@'
}

proctor_aws_account=000000000000

proctor_say() {
	printf 'proctor kit: %s\n' "$*" >&2
}

proctor_fail() {
	proctor_say "$*"
	exit 1
}

_proctor_nl='
'
_proctor_cr=$(printf '\r')

_proctor_docker_path() {
	command -v docker >/dev/null 2>&1 && return 0
	[ "$(uname -s 2>/dev/null)" = Darwin ] || return 1
	for _proctor_dp_dir in /Applications/Docker.app/Contents/Resources/bin /opt/homebrew/bin; do
		if [ -f "$_proctor_dp_dir/docker" ] && [ -x "$_proctor_dp_dir/docker" ]; then
			PATH=$PATH:$_proctor_dp_dir
			export PATH
			proctor_say "docker isn't on PATH, so $_proctor_dp_dir is added to its end"
			return 0
		fi
	done
	return 1
}

_proctor_has() {
	case $1 in
	docker) _proctor_docker_path ;;
	*) command -v "$1" >/dev/null 2>&1 ;;
	esac
}

_proctor_need() {
	_proctor_has "$1" || proctor_fail "$2 needs $1, which isn't on PATH"
}

_proctor_and() {
	_proctor_an_out=
	_proctor_an_n=$#
	_proctor_an_i=0
	for _proctor_an_item in "$@"; do
		_proctor_an_i=$((_proctor_an_i + 1))
		if [ "$_proctor_an_i" -eq 1 ]; then
			_proctor_an_out=$_proctor_an_item
		elif [ "$_proctor_an_i" -eq "$_proctor_an_n" ]; then
			_proctor_an_out="$_proctor_an_out and $_proctor_an_item"
		else
			_proctor_an_out="$_proctor_an_out, $_proctor_an_item"
		fi
	done
	printf '%s\n' "$_proctor_an_out"
}

proctor_need() {
	[ $# -ge 1 ] || proctor_fail "usage: proctor_need TOOL..."
	for _proctor_need_tool in "$@"; do
		case $_proctor_need_tool in
		'' | -* | *[!A-Za-z0-9._+-]*) proctor_fail "proctor_need takes program names, such as curl or proctor-sim-http, or compose, not '$_proctor_need_tool'" ;;
		esac
	done
	_proctor_need_missing=
	_proctor_need_compose=
	for _proctor_need_tool in "$@"; do
		if [ "$_proctor_need_tool" = compose ]; then
			_proctor_need_compose=1
			_proctor_need_tool=docker
		fi
		case " $_proctor_need_missing " in
		*" $_proctor_need_tool "*) continue ;;
		esac
		_proctor_has "$_proctor_need_tool" || _proctor_need_missing="$_proctor_need_missing${_proctor_need_missing:+ }$_proctor_need_tool"
	done
	_proctor_need_old=
	if [ -n "$_proctor_need_compose" ]; then
		case " $_proctor_need_missing " in
		*" docker "*) _proctor_need_old="Docker Compose 2.20 or later" ;;
		*)
			_proctor_need_v=$(docker compose version --short 2>/dev/null) || _proctor_need_v=
			_proctor_need_v=${_proctor_need_v#v}
			_proctor_need_major=${_proctor_need_v%%.*}
			_proctor_need_minor=${_proctor_need_v#*.}
			_proctor_need_minor=${_proctor_need_minor%%[!0-9]*}
			case $_proctor_need_major.$_proctor_need_minor in
			*[!0-9.]* | .* | *.) _proctor_need_old="Docker Compose 2.20 or later, which docker compose version doesn't report" ;;
			*)
				if [ "$_proctor_need_major" -lt 2 ] || { [ "$_proctor_need_major" -eq 2 ] && [ "$_proctor_need_minor" -lt 20 ]; }; then
					_proctor_need_old="Docker Compose 2.20 or later, not $_proctor_need_v"
				fi
				;;
			esac
			;;
		esac
	fi
	[ -n "$_proctor_need_missing$_proctor_need_old" ] || return 0
	_proctor_need_msg=
	if [ -n "$_proctor_need_missing" ]; then
		# shellcheck disable=SC2086
		_proctor_need_msg=$(_proctor_and $_proctor_need_missing)
		case $_proctor_need_missing in
		*" "*) _proctor_need_msg="$_proctor_need_msg, which aren't on PATH" ;;
		*) _proctor_need_msg="$_proctor_need_msg, which isn't on PATH" ;;
		esac
	fi
	if [ -n "$_proctor_need_old" ]; then
		_proctor_need_msg="$_proctor_need_msg${_proctor_need_msg:+, and }$_proctor_need_old"
	fi
	proctor_fail "${0##*/} needs $_proctor_need_msg"
}

_proctor_count() {
	case $2 in
	'' | *[!0-9]*) proctor_fail "$1 must be a whole number, not '$2'" ;;
	esac
	[ "${#2}" -le 6 ] || proctor_fail "$1 must be at most 6 digits long, not '$2'"
}

_proctor_name() {
	case $2 in
	'' | *[!a-z0-9_-]* | [!a-z0-9]*) proctor_fail "$1 must be lower-case letters, digits, _ and -, starting with a letter or digit, not '$2'" ;;
	esac
}

_proctor_instance() {
	[ -n "${PROCTOR_INSTANCE:-}" ] && [ -n "${PROCTOR_INSTANCE_NAME:-}" ] && [ -n "${PROCTOR_INSTANCE_DIR:-}" ] ||
		proctor_fail "$1 needs PROCTOR_INSTANCE, PROCTOR_INSTANCE_NAME and PROCTOR_INSTANCE_DIR: run the script from proctor run, or set them as docs/guides/environments.md says"
	case $PROCTOR_INSTANCE in
	'' | *[!0-9]* | 0*) proctor_fail "PROCTOR_INSTANCE must be a whole number from 1, not '$PROCTOR_INSTANCE'" ;;
	esac
	_proctor_name PROCTOR_INSTANCE_NAME "$PROCTOR_INSTANCE_NAME"
	case $PROCTOR_INSTANCE_DIR in
	/*) ;;
	*) proctor_fail "PROCTOR_INSTANCE_DIR must be an absolute path, not '$PROCTOR_INSTANCE_DIR'" ;;
	esac
	[ -d "$PROCTOR_INSTANCE_DIR" ] && [ ! -L "$PROCTOR_INSTANCE_DIR" ] ||
		proctor_fail "PROCTOR_INSTANCE_DIR $PROCTOR_INSTANCE_DIR isn't a folder"
}

_proctor_state() {
	_proctor_instance "$1"
	_proctor_state_dir=$PROCTOR_INSTANCE_DIR/.proctor-kit
	if [ ! -d "$_proctor_state_dir" ]; then
		(umask 077 && mkdir "$_proctor_state_dir") || proctor_fail "couldn't make $_proctor_state_dir"
	fi
	[ ! -L "$_proctor_state_dir" ] || proctor_fail "$_proctor_state_dir is a symbolic link"
}

proctor_instance_dir() {
	_proctor_instance proctor_instance_dir
	if [ $# -eq 0 ] || [ -z "$1" ]; then
		printf '%s\n' "$PROCTOR_INSTANCE_DIR"
		return 0
	fi
	case /$1/ in
	//* | */../* | */./*) proctor_fail "proctor_instance_dir takes a relative path without . or .. parts, not '$1'" ;;
	esac
	(umask 077 && mkdir -p "$PROCTOR_INSTANCE_DIR/$1") || proctor_fail "couldn't make $PROCTOR_INSTANCE_DIR/$1"
	printf '%s\n' "$PROCTOR_INSTANCE_DIR/$1"
}

_proctor_octets() {
	_proctor_oc_rest=$2.
	_proctor_oc_n=0
	while [ -n "$_proctor_oc_rest" ]; do
		_proctor_oc_part=${_proctor_oc_rest%%.*}
		_proctor_oc_rest=${_proctor_oc_rest#*.}
		case $_proctor_oc_part in
		'' | *[!0-9]* | 0?*) return 1 ;;
		esac
		[ "${#_proctor_oc_part}" -le 3 ] && [ "$_proctor_oc_part" -le 255 ] || return 1
		_proctor_oc_n=$((_proctor_oc_n + 1))
	done
	[ "$_proctor_oc_n" -eq "$1" ]
}

proctor_fake_subnet() {
	[ $# -le 1 ] || proctor_fail "usage: proctor_fake_subnet [INDEX]"
	_proctor_instance proctor_fake_subnet
	_proctor_fs_prefix=${proctor_fake_prefix:-192.88.99}
	_proctor_octets 3 "$_proctor_fs_prefix" ||
		proctor_fail "proctor_fake_prefix must be the first three numbers of an IPv4 /24, such as 192.88.99, not '$_proctor_fs_prefix'"
	_proctor_fs_offset=${proctor_fake_offset:-0}
	_proctor_count proctor_fake_offset "$_proctor_fs_offset"
	_proctor_fs_slice=$((_proctor_fs_offset + PROCTOR_INSTANCE - 1))
	[ "$_proctor_fs_slice" -lt 16 ] ||
		proctor_fail "proctor_fake_subnet cuts $_proctor_fs_prefix.0/24 into 16 /28 slices, one per instance from slice proctor_fake_offset ($_proctor_fs_offset), so instance $PROCTOR_INSTANCE has none; run at most $((16 - _proctor_fs_offset)) instances${proctor_fake_offset:+, or lower proctor_fake_offset}"
	_proctor_fs_base=$((_proctor_fs_slice * 16))
	if [ $# -eq 0 ] || [ -z "$1" ]; then
		printf '%s.%s/28\n' "$_proctor_fs_prefix" "$_proctor_fs_base"
		return 0
	fi
	_proctor_count INDEX "$1"
	[ "$1" -le 13 ] || proctor_fail "proctor_fake_subnet's INDEX is 0 for the gateway or 1 to 13 for a container, not $1: a /28 holds 16 addresses, and the first and last aren't for hosts"
	printf '%s.%s\n' "$_proctor_fs_prefix" $((_proctor_fs_base + 1 + $1))
}

proctor_extra_hosts() {
	[ $# -ge 2 ] || proctor_fail "usage: proctor_extra_hosts ADDRESS HOST..."
	_proctor_octets 4 "$1" || proctor_fail "proctor_extra_hosts takes an IPv4 address such as 192.88.99.2, not '$1'"
	_proctor_eh_addr=$1
	shift
	_proctor_eh_out=
	for _proctor_eh_host in "$@"; do
		case $_proctor_eh_host in
		'' | *[!a-z0-9.-]* | .* | *. | -* | *- | *..* | *.-* | *-.*)
			proctor_fail "proctor_extra_hosts takes host names in lower case, such as api.vendor.example.test, not '$_proctor_eh_host'"
			;;
		esac
		[ "${#_proctor_eh_host}" -le 253 ] || proctor_fail "the host name $_proctor_eh_host is longer than 253 characters"
		case " $_proctor_eh_out " in
		*"'$_proctor_eh_host:"*) proctor_fail "proctor_extra_hosts names $_proctor_eh_host twice" ;;
		esac
		_proctor_eh_out="$_proctor_eh_out${_proctor_eh_out:+, }'$_proctor_eh_host:$_proctor_eh_addr'"
	done
	printf '[%s]\n' "$_proctor_eh_out"
}

_proctor_tcp_open() {
	if command -v bash >/dev/null 2>&1; then
		bash -c 'exec 3<>"/dev/tcp/$1/$2"' proctor-kit "$1" "$2" >/dev/null 2>&1
	elif command -v nc >/dev/null 2>&1; then
		nc -z -w 2 "$1" "$2" >/dev/null 2>&1
	elif command -v python3 >/dev/null 2>&1; then
		python3 -I -c 'import socket, sys; socket.create_connection((sys.argv[1], int(sys.argv[2])), 2).close()' "$1" "$2" >/dev/null 2>&1
	else
		proctor_fail "checking a TCP port needs bash, nc or python3 on PATH"
	fi
}

proctor_port() {
	[ $# -eq 1 ] || proctor_fail "usage: proctor_port OFFSET"
	_proctor_instance proctor_port
	_proctor_count OFFSET "$1"
	_proctor_pt_base=${proctor_port_base:-20000}
	_proctor_pt_stride=${proctor_port_stride:-100}
	_proctor_count proctor_port_base "$_proctor_pt_base"
	_proctor_count proctor_port_stride "$_proctor_pt_stride"
	[ "$1" -lt "$_proctor_pt_stride" ] || proctor_fail "proctor_port's OFFSET $1 must be below proctor_port_stride, $_proctor_pt_stride, or it would reach the next instance's ports"
	_proctor_pt=$((_proctor_pt_base + (PROCTOR_INSTANCE - 1) * _proctor_pt_stride + $1))
	[ "$_proctor_pt" -ge 1024 ] && [ "$_proctor_pt" -le 65535 ] ||
		proctor_fail "port $_proctor_pt, instance $PROCTOR_INSTANCE's offset $1 from $_proctor_pt_base, isn't between 1024 and 65535; lower proctor_port_base or proctor_port_stride"
	_proctor_pt_wait=${proctor_port_wait:-30}
	_proctor_count proctor_port_wait "$_proctor_pt_wait"
	if _proctor_tcp_open 127.0.0.1 "$_proctor_pt"; then
		_proctor_pt_end=$(($(date +%s) + _proctor_pt_wait))
		proctor_say "port $_proctor_pt (instance $PROCTOR_INSTANCE, offset $1) is taken on 127.0.0.1; waiting up to ${_proctor_pt_wait}s for it to be released, as after the last environment's down"
		while _proctor_tcp_open 127.0.0.1 "$_proctor_pt"; do
			[ "$(date +%s)" -lt "$_proctor_pt_end" ] ||
				proctor_fail "port $_proctor_pt (instance $PROCTOR_INSTANCE, offset $1) is still taken on 127.0.0.1 after ${_proctor_pt_wait}s (proctor_port_wait); stop what listens there, or move every instance's ports with proctor_port_base"
			_proctor_sleep 0.5
		done
	fi
	printf '%s\n' "$_proctor_pt"
}

proctor_random() {
	_proctor_rn=${1:-16}
	_proctor_count BYTES "$_proctor_rn"
	[ "$_proctor_rn" -ge 1 ] && [ "$_proctor_rn" -le 256 ] || proctor_fail "proctor_random takes 1 to 256 bytes, not $_proctor_rn"
	od -An -N"$_proctor_rn" -tx1 /dev/urandom | tr -d ' \n'
	printf '\n'
}

_proctor_proc_fields() {
	if [ -r "/proc/$1/stat" ]; then
		awk '{ s = $0; sub(/.*\) /, "", s); split(s, f, " "); print f[3], f[20] }' "/proc/$1/stat" 2>/dev/null
	else
		_proctor_pf=$(ps -o pgid= -p "$1" 2>/dev/null) || return 1
		_proctor_ps=$(ps -o lstart= -p "$1" 2>/dev/null | awk '{ $1 = $1; gsub(/ /, "_"); print }')
		printf '%s %s\n' "$(printf '%s' "$_proctor_pf" | tr -d ' ')" "${_proctor_ps:-unknown}"
	fi
}

_proctor_group_alive() {
	if [ -r /proc/self/stat ]; then
		cat /proc/[0-9]*/stat 2>/dev/null |
			awk -v g="$1" '{ s = $0; sub(/.*\) /, "", s); split(s, f, " "); if (f[3] == g && f[1] != "Z") found = 1 } END { exit !found }'
	elif command -v ps >/dev/null 2>&1; then
		ps -A -o pgid= -o stat= 2>/dev/null | awk -v g="$1" '$1 == g && $2 !~ /^Z/ { found = 1 } END { exit !found }'
	else
		kill -0 "-$1" 2>/dev/null
	fi
}

_proctor_sleep() {
	sleep "$1" 2>/dev/null || sleep 1
}

proctor_start() {
	[ $# -ge 2 ] || proctor_fail "usage: proctor_start NAME PROGRAM [ARGUMENTS...]"
	_proctor_state proctor_start
	_proctor_name NAME "$1"
	_proctor_st_name=$1
	shift
	_proctor_st_rec=$_proctor_state_dir/processes
	if [ -f "$_proctor_st_rec" ] && awk -v n="$_proctor_st_name" '$1 == n { found = 1 } END { exit !found }' "$_proctor_st_rec"; then
		proctor_fail "$_proctor_st_name is already started in this instance; stop it first with proctor_stop $_proctor_st_name"
	fi
	_proctor_st_logs=$(proctor_instance_dir logs) || exit 1
	_proctor_st_log=$_proctor_st_logs/$_proctor_st_name.log
	[ ! -L "$_proctor_st_log" ] || proctor_fail "$_proctor_st_log is a symbolic link"
	(umask 077 && : >>"$_proctor_st_log") || proctor_fail "couldn't open $_proctor_st_log"
	_proctor_st_size=$(wc -c <"$_proctor_st_log" | tr -d ' ') || proctor_fail "couldn't read the size of $_proctor_st_log"
	printf '%s\n' "$_proctor_st_size" >"$_proctor_state_dir/$_proctor_st_name.logstart" || proctor_fail "couldn't write $_proctor_state_dir/$_proctor_st_name.logstart"
	if command -v setsid >/dev/null 2>&1; then
		setsid "$@" </dev/null >>"$_proctor_st_log" 2>&1 &
	elif command -v perl >/dev/null 2>&1; then
		perl -e 'setpgrp(0, 0) or die "setpgrp: $!\n"; exec { $ARGV[0] } @ARGV or die "cannot run $ARGV[0]: $!\n"' "$@" </dev/null >>"$_proctor_st_log" 2>&1 &
	else
		set -m 2>/dev/null
		"$@" </dev/null >>"$_proctor_st_log" 2>&1 &
		set +m 2>/dev/null
	fi
	_proctor_st_pid=$!
	_proctor_st_tries=0
	while :; do
		_proctor_st_fields=$(_proctor_proc_fields "$_proctor_st_pid") || _proctor_st_fields=
		case $_proctor_st_fields in
		"$_proctor_st_pid "*) break ;;
		esac
		_proctor_st_tries=$((_proctor_st_tries + 1))
		if [ -z "$_proctor_st_fields" ] && ! kill -0 "$_proctor_st_pid" 2>/dev/null; then
			proctor_say "$_proctor_st_name (pid $_proctor_st_pid) exited as it started; the last lines of $_proctor_st_log:"
			tail -n 20 "$_proctor_st_log" >&2 2>/dev/null || :
			exit 1
		fi
		if [ "$_proctor_st_tries" -ge 100 ]; then
			kill -KILL "$_proctor_st_pid" 2>/dev/null || :
			proctor_fail "$_proctor_st_name (pid $_proctor_st_pid) didn't get a process group of its own within 2s, so it was killed; starting a process needs setsid or perl on PATH"
		fi
		_proctor_sleep 0.02
	done
	printf '%s %s %s\n' "$_proctor_st_name" "$_proctor_st_pid" "$_proctor_st_fields" >>"$_proctor_st_rec"
	proctor_say "started $_proctor_st_name (pid $_proctor_st_pid), its output in $_proctor_st_log"
}

_proctor_stop_one() {
	_proctor_so_name=$1
	_proctor_so_pid=$2
	_proctor_so_started=$3
	_proctor_so_now=$(_proctor_proc_fields "$_proctor_so_pid") || _proctor_so_now=
	if [ -n "$_proctor_so_now" ] && [ "$_proctor_so_now" != "$_proctor_so_pid $_proctor_so_started" ]; then
		case $_proctor_so_started in
		unknown) ;;
		*)
			proctor_say "$_proctor_so_name (pid $_proctor_so_pid) has already exited, and its pid now belongs to another process, which is left alone"
			return 0
			;;
		esac
	fi
	if ! _proctor_group_alive "$_proctor_so_pid"; then
		proctor_say "$_proctor_so_name (pid $_proctor_so_pid) had already exited"
		return 0
	fi
	kill -TERM "-$_proctor_so_pid" 2>/dev/null || :
	_proctor_so_grace=${proctor_stop_grace:-10}
	_proctor_count proctor_stop_grace "$_proctor_so_grace"
	_proctor_so_end=$(($(date +%s) + _proctor_so_grace + 1))
	while _proctor_group_alive "$_proctor_so_pid"; do
		if [ "$(date +%s)" -ge "$_proctor_so_end" ]; then
			kill -KILL "-$_proctor_so_pid" 2>/dev/null || :
			_proctor_sleep 0.2
			if _proctor_group_alive "$_proctor_so_pid"; then
				proctor_say "couldn't stop $_proctor_so_name (process group $_proctor_so_pid), even with SIGKILL"
				return 1
			fi
			proctor_say "stopped $_proctor_so_name (process group $_proctor_so_pid) with SIGKILL, after ${_proctor_so_grace}s of SIGTERM"
			return 0
		fi
		_proctor_sleep 0.1
	done
	proctor_say "stopped $_proctor_so_name (process group $_proctor_so_pid)"
}

proctor_stop() {
	[ $# -eq 1 ] || proctor_fail "usage: proctor_stop NAME"
	_proctor_state proctor_stop
	_proctor_name NAME "$1"
	_proctor_sp_rec=$_proctor_state_dir/processes
	_proctor_sp_line=
	[ -f "$_proctor_sp_rec" ] && _proctor_sp_line=$(awk -v n="$1" '$1 == n' "$_proctor_sp_rec")
	[ -n "$_proctor_sp_line" ] || proctor_fail "no process named $1 was started in this instance"
	_proctor_sp_pid=$(printf '%s\n' "$_proctor_sp_line" | awk '{ print $2 }')
	_proctor_sp_started=$(printf '%s\n' "$_proctor_sp_line" | awk '{ print $4 }')
	_proctor_stop_one "$1" "$_proctor_sp_pid" "$_proctor_sp_started" || return 1
	awk -v n="$1" '$1 != n' "$_proctor_sp_rec" >"$_proctor_sp_rec.part" && mv -f "$_proctor_sp_rec.part" "$_proctor_sp_rec"
}

proctor_stop_all() {
	_proctor_state proctor_stop_all
	_proctor_sa_failed=0
	_proctor_sa_rec=$_proctor_state_dir/processes
	if [ -f "$_proctor_sa_rec" ]; then
		_proctor_sa_list=$(sed -n '1!G;h;$p' "$_proctor_sa_rec")
		while read -r _proctor_sa_name _proctor_sa_pid _proctor_sa_pgid _proctor_sa_started; do
			[ -n "$_proctor_sa_name$_proctor_sa_pid" ] || continue
			case $_proctor_sa_pid in
			'' | *[!0-9]*) _proctor_sa_pgid=x ;;
			esac
			if [ "$_proctor_sa_pgid" != "$_proctor_sa_pid" ] || [ -z "$_proctor_sa_started" ]; then
				proctor_say "a line of $_proctor_sa_rec isn't NAME PID PGID START, so its process isn't stopped: $_proctor_sa_name"
				_proctor_sa_failed=1
				continue
			fi
			_proctor_stop_one "$_proctor_sa_name" "$_proctor_sa_pid" "$_proctor_sa_started" || _proctor_sa_failed=1
		done <<EOF
$_proctor_sa_list
EOF
		[ "$_proctor_sa_failed" -ne 0 ] || rm -f "$_proctor_sa_rec"
	fi
	_proctor_sa_rec=$_proctor_state_dir/compose
	if [ -f "$_proctor_sa_rec" ]; then
		_proctor_need docker proctor_stop_all
		_proctor_sa_list=$(sed -n '1!G;h;$p' "$_proctor_sa_rec")
		_proctor_sa_cfailed=0
		while read -r _proctor_sa_project; do
			[ -n "$_proctor_sa_project" ] || continue
			if docker compose --project-name "$_proctor_sa_project" down --volumes --remove-orphans --timeout "${proctor_stop_grace:-10}" >>"$_proctor_state_dir/compose.log" 2>&1; then
				proctor_say "stopped the Compose project $_proctor_sa_project"
			else
				proctor_say "couldn't stop the Compose project $_proctor_sa_project; see $_proctor_state_dir/compose.log"
				_proctor_sa_cfailed=1
			fi
		done <<EOF
$_proctor_sa_list
EOF
		if [ "$_proctor_sa_cfailed" -eq 0 ]; then
			rm -f "$_proctor_sa_rec"
		else
			_proctor_sa_failed=1
		fi
	fi
	return "$_proctor_sa_failed"
}

_proctor_wait_args() {
	_proctor_wa_seconds=${1:-${proctor_wait_seconds:-60}}
	_proctor_count SECONDS "$_proctor_wa_seconds"
	_proctor_wa_pid=
	_proctor_wa_name=${2:-}
	if [ -n "$_proctor_wa_name" ]; then
		_proctor_state "$3"
		_proctor_name NAME "$_proctor_wa_name"
		[ -f "$_proctor_state_dir/processes" ] &&
			_proctor_wa_pid=$(awk -v n="$_proctor_wa_name" '$1 == n { print $2 }' "$_proctor_state_dir/processes")
		[ -n "$_proctor_wa_pid" ] || proctor_fail "$3: no process named $_proctor_wa_name was started in this instance"
	fi
	_proctor_wa_end=$(($(date +%s) + _proctor_wa_seconds))
}

_proctor_wait_exited() {
	[ -n "$_proctor_wa_pid" ] || return 0
	_proctor_group_alive "$_proctor_wa_pid" && return 0
	proctor_say "$_proctor_wa_name (pid $_proctor_wa_pid) exited before $1; the last lines of $PROCTOR_INSTANCE_DIR/logs/$_proctor_wa_name.log:"
	tail -n 20 "$PROCTOR_INSTANCE_DIR/logs/$_proctor_wa_name.log" >&2 2>/dev/null || :
	exit 1
}

proctor_wait_tcp() {
	[ $# -ge 1 ] && [ $# -le 3 ] || proctor_fail "usage: proctor_wait_tcp HOST:PORT [SECONDS [NAME]]"
	case $1 in
	*:*) ;;
	*) proctor_fail "proctor_wait_tcp takes HOST:PORT, not '$1'" ;;
	esac
	_proctor_wt_host=${1%:*}
	_proctor_wt_port=${1##*:}
	_proctor_wt_host=${_proctor_wt_host#\[}
	_proctor_wt_host=${_proctor_wt_host%\]}
	_proctor_count PORT "$_proctor_wt_port"
	[ -n "$_proctor_wt_host" ] || proctor_fail "proctor_wait_tcp takes HOST:PORT, not '$1'"
	_proctor_wait_args "${2:-}" "${3:-}" proctor_wait_tcp
	while ! _proctor_tcp_open "$_proctor_wt_host" "$_proctor_wt_port"; do
		_proctor_wait_exited "anything listened on $1"
		if [ "$(date +%s)" -ge "$_proctor_wa_end" ]; then
			proctor_fail "gave up after ${_proctor_wa_seconds}s waiting for a TCP listener on $1${_proctor_wa_name:+ ($_proctor_wa_name)}: nothing accepted a connection"
		fi
		_proctor_sleep 0.2
	done
	proctor_say "$1 accepts connections${_proctor_wa_name:+ ($_proctor_wa_name)}"
}

proctor_wait_http() {
	[ $# -ge 1 ] && [ $# -le 3 ] || proctor_fail "usage: proctor_wait_http URL [SECONDS [NAME]]"
	case $1 in
	http://*@* | https://*@*) proctor_fail "proctor_wait_http won't wait on a URL with a user or password in it, since it names the URL in its messages" ;;
	http://?* | https://?*) ;;
	*) proctor_fail "proctor_wait_http takes an http:// or https:// URL, not '$1'" ;;
	esac
	_proctor_need curl proctor_wait_http
	_proctor_wait_args "${2:-}" "${3:-}" proctor_wait_http
	_proctor_wh_last="nothing answered"
	while :; do
		if [ -n "${proctor_wait_cacert:-}" ]; then
			_proctor_wh_code=$(curl -sS -o /dev/null -w '%{http_code}' --max-time 2 --noproxy '*' --cacert "$proctor_wait_cacert" "$1" 2>/dev/null) || _proctor_wh_code=000
		else
			_proctor_wh_code=$(curl -sS -o /dev/null -w '%{http_code}' --max-time 2 --noproxy '*' "$1" 2>/dev/null) || _proctor_wh_code=000
		fi
		case $_proctor_wh_code in
		2?? | 3??) break ;;
		000) _proctor_wh_last="nothing answered" ;;
		*) _proctor_wh_last="the last answer was HTTP $_proctor_wh_code" ;;
		esac
		_proctor_wait_exited "$1 answered"
		if [ "$(date +%s)" -ge "$_proctor_wa_end" ]; then
			proctor_fail "gave up after ${_proctor_wa_seconds}s waiting for $1${_proctor_wa_name:+ ($_proctor_wa_name)} to answer with a 2xx or 3xx status: $_proctor_wh_last"
		fi
		_proctor_sleep 0.2
	done
	proctor_say "$1 answers HTTP $_proctor_wh_code${_proctor_wa_name:+ ($_proctor_wa_name)}"
}

proctor_wait_log() {
	[ $# -ge 2 ] && [ $# -le 3 ] || proctor_fail "usage: proctor_wait_log NAME PATTERN [SECONDS]"
	[ -n "$2" ] || proctor_fail "proctor_wait_log's PATTERN is empty, which every line matches"
	_proctor_one_line "proctor_wait_log's PATTERN" "$2"
	_proctor_wl_rc=0
	printf '\n' | grep -E -- "$2" >/dev/null 2>&1 || _proctor_wl_rc=$?
	[ "$_proctor_wl_rc" -le 1 ] || proctor_fail "proctor_wait_log's PATTERN isn't an extended regular expression grep -E reads: $2"
	_proctor_wait_args "${3:-}" "$1" proctor_wait_log
	_proctor_wl_log=$PROCTOR_INSTANCE_DIR/logs/$1.log
	_proctor_wl_from=0
	if [ -f "$_proctor_state_dir/$1.logstart" ]; then
		_proctor_wl_from=$(sed -n 1p "$_proctor_state_dir/$1.logstart")
		case $_proctor_wl_from in
		'' | *[!0-9]*) _proctor_wl_from=0 ;;
		esac
	fi
	while ! tail -c +"$((_proctor_wl_from + 1))" "$_proctor_wl_log" 2>/dev/null | grep -Eq -- "$2"; do
		if ! _proctor_group_alive "$_proctor_wa_pid"; then
			tail -c +"$((_proctor_wl_from + 1))" "$_proctor_wl_log" 2>/dev/null | grep -Eq -- "$2" && break
			_proctor_wait_exited "a line matched $2"
		fi
		if [ "$(date +%s)" -ge "$_proctor_wa_end" ]; then
			proctor_say "gave up after ${_proctor_wa_seconds}s waiting for a line that $1 wrote since proctor_start started it to match $2; the last lines of $_proctor_wl_log:"
			tail -n 20 "$_proctor_wl_log" >&2 2>/dev/null || :
			exit 1
		fi
		_proctor_sleep 0.2
	done
	proctor_say "a line of $1's log matches $2"
}

_proctor_running() {
	if [ -r "/proc/$1/stat" ]; then
		awk '{ s = $0; sub(/.*\) /, "", s); exit (substr(s, 1, 1) == "Z") }' "/proc/$1/stat" 2>/dev/null
	else
		_proctor_rs=$(ps -o stat= -p "$1" 2>/dev/null) || return 1
		case $_proctor_rs in
		'' | *Z*) return 1 ;;
		esac
	fi
}

proctor_wait_cmd() {
	_proctor_wc_usage="usage: proctor_wait_cmd SECONDS [NAME] -- COMMAND [ARGUMENTS...]"
	[ $# -ge 3 ] || proctor_fail "$_proctor_wc_usage"
	_proctor_wc_seconds=$1
	_proctor_wc_name=
	if [ "$2" = -- ]; then
		shift 2
	else
		[ $# -ge 4 ] && [ "$3" = -- ] || proctor_fail "$_proctor_wc_usage"
		_proctor_wc_name=$2
		shift 3
	fi
	[ -n "$1" ] || proctor_fail "$_proctor_wc_usage"
	command -v "$1" >/dev/null 2>&1 || proctor_fail "proctor_wait_cmd's COMMAND $1 isn't a program on PATH, a function or a builtin"
	_proctor_count SECONDS "$_proctor_wc_seconds"
	[ "$_proctor_wc_seconds" -ge 1 ] || proctor_fail "proctor_wait_cmd's SECONDS must be at least 1"
	_proctor_wait_args "$_proctor_wc_seconds" "$_proctor_wc_name" proctor_wait_cmd
	_proctor_wc_prog=${1##*/}
	_proctor_wc_out=$(umask 077 && mktemp "${TMPDIR:-/tmp}/proctor-kit.XXXXXX") || proctor_fail "couldn't make a temporary file"
	while :; do
		"$@" </dev/null >"$_proctor_wc_out" 2>&1 &
		_proctor_wc_pid=$!
		while _proctor_running "$_proctor_wc_pid"; do
			if [ "$(date +%s)" -gt "$_proctor_wa_end" ]; then
				kill -TERM "$_proctor_wc_pid" 2>/dev/null || :
				wait "$_proctor_wc_pid" 2>/dev/null || :
				rm -f "$_proctor_wc_out"
				proctor_fail "gave up after ${_proctor_wa_seconds}s waiting for $_proctor_wc_prog${_proctor_wa_name:+ ($_proctor_wa_name)} to succeed: the last try was still running, and was stopped"
			fi
			_proctor_sleep 0.05
		done
		_proctor_wc_rc=0
		wait "$_proctor_wc_pid" || _proctor_wc_rc=$?
		[ "$_proctor_wc_rc" -ne 0 ] || break
		if [ -n "$_proctor_wa_pid" ] && ! _proctor_group_alive "$_proctor_wa_pid"; then
			rm -f "$_proctor_wc_out"
			_proctor_wait_exited "$_proctor_wc_prog succeeded"
		fi
		if [ "$(date +%s)" -ge "$_proctor_wa_end" ]; then
			if [ -s "$_proctor_wc_out" ]; then
				proctor_say "gave up after ${_proctor_wa_seconds}s waiting for $_proctor_wc_prog${_proctor_wa_name:+ ($_proctor_wa_name)} to succeed: the last try exited with status $_proctor_wc_rc, and the last lines it wrote were:"
				tail -n 10 "$_proctor_wc_out" | sed 's/^/  /' >&2
				rm -f "$_proctor_wc_out"
				exit 1
			fi
			rm -f "$_proctor_wc_out"
			proctor_fail "gave up after ${_proctor_wa_seconds}s waiting for $_proctor_wc_prog${_proctor_wa_name:+ ($_proctor_wa_name)} to succeed: the last try exited with status $_proctor_wc_rc, and wrote nothing"
		fi
		_proctor_sleep 0.2
	done
	rm -f "$_proctor_wc_out"
	proctor_say "$_proctor_wc_prog succeeded${_proctor_wa_name:+ ($_proctor_wa_name)}"
}

proctor_wait_file() {
	[ $# -ge 1 ] && [ $# -le 3 ] || proctor_fail "usage: proctor_wait_file PATH [SECONDS [NAME]]"
	case $1 in
	/*) ;;
	*) proctor_fail "proctor_wait_file takes an absolute path, not '$1'" ;;
	esac
	_proctor_wait_args "${2:-}" "${3:-}" proctor_wait_file
	while :; do
		[ ! -L "$1" ] || proctor_fail "$1 is a symbolic link; proctor_wait_file waits for a regular file"
		if [ -e "$1" ]; then
			[ -f "$1" ] || proctor_fail "$1 isn't a regular file"
			[ ! -s "$1" ] || break
			_proctor_wf_last="it is empty"
		else
			_proctor_wf_last="it doesn't exist"
		fi
		_proctor_wait_exited "$1 was written"
		if [ "$(date +%s)" -ge "$_proctor_wa_end" ]; then
			proctor_fail "gave up after ${_proctor_wa_seconds}s waiting for $1${_proctor_wa_name:+ ($_proctor_wa_name)} to be a file with something in it: $_proctor_wf_last"
		fi
		_proctor_sleep 0.2
	done
	proctor_say "$1 is written${_proctor_wa_name:+ ($_proctor_wa_name)}"
}

_proctor_var_name() {
	case $2 in
	'' | [0-9]* | *[!A-Za-z0-9_]*) proctor_fail "$1 must be letters, digits and _, not starting with a digit, not '$2'" ;;
	esac
}

_proctor_one_line() {
	case $2 in
	*"$_proctor_nl"* | *"$_proctor_cr"*) proctor_fail "$1 holds a line break; the value isn't written, and isn't shown" ;;
	esac
}

proctor_env() {
	[ $# -eq 2 ] || proctor_fail "usage: proctor_env NAME VALUE"
	_proctor_var_name "proctor_env's NAME" "$1"
	_proctor_one_line "the value of $1" "$2"
	[ -n "${PROCTOR_ENV_FILE:-}" ] || proctor_fail "PROCTOR_ENV_FILE isn't set: run the script from proctor run, or set it to a file of your own"
	case $PROCTOR_ENV_FILE in
	/*) ;;
	*) proctor_fail "PROCTOR_ENV_FILE must be an absolute path, not '$PROCTOR_ENV_FILE'" ;;
	esac
	[ ! -L "$PROCTOR_ENV_FILE" ] || proctor_fail "PROCTOR_ENV_FILE $PROCTOR_ENV_FILE is a symbolic link"
	if [ ! -e "$PROCTOR_ENV_FILE" ]; then
		(umask 077 && : >"$PROCTOR_ENV_FILE") || proctor_fail "couldn't make $PROCTOR_ENV_FILE"
	fi
	[ -f "$PROCTOR_ENV_FILE" ] || proctor_fail "PROCTOR_ENV_FILE $PROCTOR_ENV_FILE isn't a regular file"
	chmod 600 "$PROCTOR_ENV_FILE" || proctor_fail "couldn't make $PROCTOR_ENV_FILE private (mode 0600)"
	if grep -q "^$1=" "$PROCTOR_ENV_FILE"; then
		proctor_fail "$1 is already in PROCTOR_ENV_FILE; Proctor refuses a name set twice"
	fi
	printf '%s=%s\n' "$1" "$2" >>"$PROCTOR_ENV_FILE" || proctor_fail "couldn't write $1 to $PROCTOR_ENV_FILE"
}

proctor_yaml() {
	[ $# -eq 1 ] || proctor_fail "usage: proctor_yaml VALUE"
	_proctor_one_line "proctor_yaml's value" "$1"
	_proctor_ym_rest=$(printf '%s' "$1" | tr -d '\t')
	case $_proctor_ym_rest in
	*[[:cntrl:]]*) proctor_fail "proctor_yaml's value holds a control character, which a YAML line can't hold; it isn't written, and isn't shown" ;;
	esac
	_proctor_ym_rest=$1
	_proctor_ym_out=
	while :; do
		case $_proctor_ym_rest in
		*\'*)
			_proctor_ym_out="$_proctor_ym_out${_proctor_ym_rest%%\'*}''"
			_proctor_ym_rest=${_proctor_ym_rest#*\'}
			;;
		*)
			_proctor_ym_out="$_proctor_ym_out$_proctor_ym_rest"
			break
			;;
		esac
	done
	printf "'%s'\n" "$_proctor_ym_out"
}

proctor_write() {
	[ $# -eq 1 ] || proctor_fail "usage: proctor_write FILE < CONTENT"
	case $1 in
	/*) ;;
	*) proctor_fail "proctor_write takes an absolute path, not '$1'" ;;
	esac
	[ ! -L "$1" ] || proctor_fail "$1 is a symbolic link; proctor_write writes only a new file or over a regular one"
	[ ! -e "$1" ] || [ -f "$1" ] || proctor_fail "$1 isn't a regular file"
	_proctor_wr_dir=$(dirname "$1")
	[ -d "$_proctor_wr_dir" ] || proctor_fail "the folder of $1 doesn't exist"
	_proctor_wr_tmp=$(umask 077 && mktemp "$_proctor_wr_dir/.proctor-kit.XXXXXX") || proctor_fail "couldn't make a file in $_proctor_wr_dir"
	if ! cat >"$_proctor_wr_tmp" || ! chmod 600 "$_proctor_wr_tmp" || ! mv -f "$_proctor_wr_tmp" "$1"; then
		rm -f "$_proctor_wr_tmp"
		proctor_fail "couldn't write $1"
	fi
}

proctor_compose() {
	_proctor_instance proctor_compose
	_proctor_need docker proctor_compose
	docker compose --project-name "$PROCTOR_INSTANCE_NAME" "$@"
}

_proctor_compose_up() {
	_proctor_cu_project=$1
	shift
	_proctor_state proctor_compose_up
	_proctor_need docker proctor_compose_up
	docker info >/dev/null 2>&1 || proctor_fail "Docker isn't running, or this user can't reach it"
	_proctor_cu_rec=$_proctor_state_dir/compose
	if [ ! -f "$_proctor_cu_rec" ] || ! grep -qx "$_proctor_cu_project" "$_proctor_cu_rec"; then
		printf '%s\n' "$_proctor_cu_project" >>"$_proctor_cu_rec"
	fi
	_proctor_cu_n=$#
	while [ "$_proctor_cu_n" -gt 0 ]; do
		[ -f "$1" ] || proctor_fail "the Compose file $1 doesn't exist"
		set -- "$@" -f "$1"
		shift
		_proctor_cu_n=$((_proctor_cu_n - 1))
	done
	_proctor_cu_wait=${proctor_wait_seconds:-120}
	_proctor_count proctor_wait_seconds "$_proctor_cu_wait"
	_proctor_cu_log=$(proctor_instance_dir logs) || exit 1
	_proctor_cu_log=$_proctor_cu_log/compose-$_proctor_cu_project.log
	if ! docker compose --project-name "$_proctor_cu_project" "$@" up --detach --wait --wait-timeout "$_proctor_cu_wait" >>"$_proctor_cu_log" 2>&1; then
		docker compose --project-name "$_proctor_cu_project" "$@" logs --no-color --tail 50 >>"$_proctor_cu_log" 2>&1 || :
		proctor_fail "the Compose project $_proctor_cu_project didn't start, or a service wasn't healthy within ${_proctor_cu_wait}s; its output and logs are in $_proctor_cu_log"
	fi
	proctor_say "started the Compose project $_proctor_cu_project"
}

proctor_compose_up() {
	[ $# -ge 1 ] || proctor_fail "usage: proctor_compose_up COMPOSE_FILE..."
	_proctor_instance proctor_compose_up
	_proctor_compose_up "$PROCTOR_INSTANCE_NAME" "$@"
}

proctor_compose_run_logged() {
	_proctor_rl_usage="usage: proctor_compose_run_logged [-e NAME=VALUE] [-v VOLUME] [-w DIR] [-u USER] [--entrypoint PROGRAM] [-l LABEL=VALUE] [--no-deps] SERVICE [ARGS...]"
	[ $# -ge 1 ] || proctor_fail "$_proctor_rl_usage"
	_proctor_instance proctor_compose_run_logged
	_proctor_need docker proctor_compose_run_logged
	_proctor_rl_service=
	_proctor_rl_option=
	for _proctor_rl_arg in "$@"; do
		if [ -n "$_proctor_rl_option" ]; then
			case $_proctor_rl_arg in
			'' | -* | *"$_proctor_nl"* | *"$_proctor_cr"*) proctor_fail "proctor_compose_run_logged's $_proctor_rl_option needs a value on one line that doesn't start with -" ;;
			esac
			case $_proctor_rl_option in
			-e | --env)
				case ${_proctor_rl_arg%%=*} in
				[!A-Za-z_]* | *[!A-Za-z0-9_]*) proctor_fail "proctor_compose_run_logged's $_proctor_rl_option takes NAME=VALUE or NAME, with a NAME of letters, digits and _; the value isn't shown" ;;
				esac
				;;
			esac
			_proctor_rl_option=
			continue
		fi
		case $_proctor_rl_arg in
		-e | --env | -v | --volume | -w | --workdir | -u | --user | --entrypoint | -l | --label) _proctor_rl_option=$_proctor_rl_arg ;;
		--no-deps) ;;
		-*) proctor_fail "proctor_compose_run_logged takes the run options -e, -v, -w, -u, --entrypoint, -l and --no-deps, each value as the next argument, before SERVICE, not '$_proctor_rl_arg'" ;;
		*)
			_proctor_rl_service=$_proctor_rl_arg
			break
			;;
		esac
	done
	[ -z "$_proctor_rl_option" ] || proctor_fail "proctor_compose_run_logged's $_proctor_rl_option needs a value, then SERVICE"
	[ -n "$_proctor_rl_service" ] || proctor_fail "$_proctor_rl_usage"
	case $_proctor_rl_service in
	*[!A-Za-z0-9._-]*) proctor_fail "proctor_compose_run_logged's SERVICE must be a Compose service name, not '$_proctor_rl_service'" ;;
	esac
	_proctor_rl_log=${proctor_app_log:-}
	case $_proctor_rl_log in
	/*) ;;
	*) proctor_fail "proctor_compose_run_logged needs proctor_app_log, the absolute path of the binding's app_logs.file, not '$_proctor_rl_log'" ;;
	esac
	[ ! -L "$_proctor_rl_log" ] || proctor_fail "$_proctor_rl_log is a symbolic link"
	[ ! -e "$_proctor_rl_log" ] || [ -f "$_proctor_rl_log" ] || proctor_fail "$_proctor_rl_log isn't a regular file"
	[ -d "$(dirname "$_proctor_rl_log")" ] || proctor_fail "the folder of $_proctor_rl_log doesn't exist"
	(umask 077 && : >>"$_proctor_rl_log") || proctor_fail "couldn't open $_proctor_rl_log"
	_proctor_rl_level=${proctor_log_level:-INFO}
	case $_proctor_rl_level in
	'' | *[!A-Za-z]*) proctor_fail "proctor_log_level must be letters, such as INFO or ERROR, not '$_proctor_rl_level'" ;;
	esac
	_proctor_rl_awk=
	case $(awk -W version 2>&1 </dev/null) in
	mawk*) _proctor_rl_awk=-Winteractive ;;
	esac
	{
		_proctor_rl_rc=$(
			{
				{
					_proctor_rl_st=0
					docker compose --project-name "$PROCTOR_INSTANCE_NAME" --progress quiet run --rm -T "$@" 2>&1 1>&3 3>&- 4>&- || _proctor_rl_st=$?
					printf '%s\n' "$_proctor_rl_st" >&4
				} | LC_ALL=C awk ${_proctor_rl_awk:+"$_proctor_rl_awk"} -v level="$_proctor_rl_level" -v service="$_proctor_rl_service" '
					BEGIN { for (i = 1; i < 32; i++) ctl = ctl sprintf("%c", i) }
					function esc(s, out, i, n, c, k) {
						out = ""
						n = length(s)
						for (i = 1; i <= n; i++) {
							c = substr(s, i, 1)
							if (c == "\\") out = out "\\\\"
							else if (c == "\"") out = out "\\\""
							else if (c == "\t") out = out "\\t"
							else if ((k = index(ctl, c)) > 0) out = out sprintf("\\u%04x", k)
							else out = out c
						}
						return out
					}
					{
						line = $0
						sub(/\r$/, "", line)
						if (line == "") next
						if (line ~ /^[ \t]*\{.*\}[ \t]*$/) print line
						else printf "{\"level\":\"%s\",\"msg\":\"%s\",\"service\":\"%s\",\"stream\":\"stderr\"}\n", level, esc(line), service
						fflush()
					}' >>"$_proctor_rl_log"
			} 4>&1
		)
	} 3>&1
	case $_proctor_rl_rc in
	'' | *[!0-9]*) proctor_fail "proctor_compose_run_logged couldn't tell how $_proctor_rl_service exited" ;;
	esac
	return "$_proctor_rl_rc"
}

proctor_compose_logs() {
	[ $# -ge 1 ] && [ $# -le 2 ] || proctor_fail "usage: proctor_compose_logs SERVICE [NAME]"
	_proctor_instance proctor_compose_logs
	_proctor_need docker proctor_compose_logs
	case $1 in
	'' | -* | *[!A-Za-z0-9._-]*) proctor_fail "proctor_compose_logs's SERVICE must be a Compose service name, not '$1'" ;;
	esac
	_proctor_cl_name=${2:-$1}
	case $_proctor_cl_name in
	'' | *[!a-z0-9_-]* | [!a-z0-9]*)
		[ $# -eq 2 ] || proctor_fail "the service $1 isn't a name proctor_start takes; give proctor_compose_logs a NAME of lower-case letters, digits, _ and -"
		;;
	esac
	_proctor_name NAME "$_proctor_cl_name"
	_proctor_cl_id=$(docker compose --project-name "$PROCTOR_INSTANCE_NAME" ps --quiet --status running "$1" 2>/dev/null) || _proctor_cl_id=
	[ -n "$_proctor_cl_id" ] ||
		proctor_fail "the service $1 of the Compose project $PROCTOR_INSTANCE_NAME isn't running; start it with proctor_compose_up before following its logs"
	proctor_start "$_proctor_cl_name" docker compose --project-name "$PROCTOR_INSTANCE_NAME" logs --follow --no-color --no-log-prefix "$1"
}

_proctor_kit_file() {
	[ -n "${PROCTOR_KIT_DIR:-}" ] && [ -f "$PROCTOR_KIT_DIR/$1" ] ||
		proctor_fail "PROCTOR_KIT_DIR doesn't hold $1: run the script from proctor run, or write the kit with proctor kit DIR and set PROCTOR_KIT_DIR to DIR"
	printf '%s\n' "$PROCTOR_KIT_DIR/$1"
}

_proctor_local_url() {
	_proctor_lu=$2
	case $_proctor_lu in
	http://*) _proctor_lu=${_proctor_lu#http://} ;;
	https://*) _proctor_lu=${_proctor_lu#https://} ;;
	*) proctor_fail "$1 must be an http:// or https:// URL, not '$2'" ;;
	esac
	case $_proctor_lu in
	*/?*) proctor_fail "$1 must be a scheme, a host and a port with no path, not '$2'" ;;
	esac
	_proctor_lu=${_proctor_lu%/}
	case $_proctor_lu in
	*@* | *\?* | *\#*) proctor_fail "$1 must be a scheme, a host and a port only, not '$2'" ;;
	\[::1\] | \[::1\]:*) return 0 ;;
	esac
	_proctor_lu=${_proctor_lu%:*}
	_proctor_lu=$(printf '%s' "$_proctor_lu" | tr '[:upper:]' '[:lower:]')
	case $_proctor_lu in
	*amazonaws.com | *amazonaws.com.cn | *.api.aws | *.on.aws | *.aws)
		proctor_fail "$1 $2 is an AWS address; the kit sends AWS requests only to a local emulator"
		;;
	localhost | *.localhost | *.internal) return 0 ;;
	127.*.*.*)
		case $_proctor_lu in
		*[!0-9.]*) ;;
		*) return 0 ;;
		esac
		;;
	esac
	case $_proctor_lu in
	*.*) proctor_fail "$1 $2 isn't a local address: give 127.0.0.1, localhost, a name under .localhost or .internal, or a single-label name such as a Compose service" ;;
	'') proctor_fail "$1 '$2' has no host" ;;
	esac
}

proctor_aws_use() {
	[ $# -ge 1 ] && [ $# -le 2 ] || proctor_fail "usage: proctor_aws_use ENDPOINT [REGION]"
	_proctor_local_url "the AWS endpoint" "$1"
	_proctor_au_region=${2:-us-east-1}
	case $_proctor_au_region in
	*[!a-z0-9-]* | '') proctor_fail "the region must be lower-case letters, digits and -, not '$_proctor_au_region'" ;;
	esac
	for _proctor_au_var in $(env | sed -n 's/^\(AWS_[A-Za-z0-9_]*\)=.*/\1/p'); do
		unset "$_proctor_au_var"
	done
	AWS_ENDPOINT_URL=${1%/}
	AWS_ACCESS_KEY_ID=proctorkitlocal
	AWS_SECRET_ACCESS_KEY=proctor-kit-local-not-a-secret
	AWS_REGION=$_proctor_au_region
	AWS_DEFAULT_REGION=$_proctor_au_region
	AWS_CONFIG_FILE=/dev/null
	AWS_SHARED_CREDENTIALS_FILE=/dev/null
	AWS_EC2_METADATA_DISABLED=true
	AWS_PAGER=
	export AWS_ENDPOINT_URL AWS_ACCESS_KEY_ID AWS_SECRET_ACCESS_KEY AWS_REGION AWS_DEFAULT_REGION
	export AWS_CONFIG_FILE AWS_SHARED_CREDENTIALS_FILE AWS_EC2_METADATA_DISABLED AWS_PAGER
	_proctor_aws_checked=
}

_proctor_aws_ready() {
	[ -n "${AWS_ENDPOINT_URL:-}" ] && [ "${AWS_ACCESS_KEY_ID:-}" = proctorkitlocal ] ||
		proctor_fail "$1 needs proctor_aws_use first, so every AWS variable points at the emulator"
	_proctor_local_url "AWS_ENDPOINT_URL" "$AWS_ENDPOINT_URL"
	_proctor_need curl "$1"
}

proctor_aws_check() {
	[ $# -le 1 ] || proctor_fail "usage: proctor_aws_check [ACCOUNT]"
	_proctor_aws_ready proctor_aws_check
	_proctor_ac_want=${1:-$proctor_aws_account}
	case $_proctor_ac_want in
	[0-9][0-9][0-9][0-9][0-9][0-9][0-9][0-9][0-9][0-9][0-9][0-9]) ;;
	*) proctor_fail "the emulator's account must be 12 digits, not '$_proctor_ac_want'" ;;
	esac
	_proctor_ac_body=$(curl -sS --noproxy '*' --max-time 10 -X POST \
		-H "Authorization: AWS4-HMAC-SHA256 Credential=$AWS_ACCESS_KEY_ID/20000101/$AWS_REGION/sts/aws4_request, SignedHeaders=host, Signature=0" \
		-H 'Content-Type: application/x-www-form-urlencoded' \
		--data 'Action=GetCallerIdentity&Version=2011-06-15' "$AWS_ENDPOINT_URL/" 2>&1) || _proctor_ac_body=
	_proctor_ac_account=$(printf '%s\n' "$_proctor_ac_body" | sed -n 's/.*<Account>\([0-9]*\)<\/Account>.*/\1/p' | sed -n 1p)
	[ -n "$_proctor_ac_account" ] ||
		proctor_fail "$AWS_ENDPOINT_URL didn't answer STS GetCallerIdentity with an account, so it can't be shown to be the emulator; nothing more is sent to it"
	[ "$_proctor_ac_account" = "$_proctor_ac_want" ] ||
		proctor_fail "$AWS_ENDPOINT_URL answered for AWS account $_proctor_ac_account, not the emulator's $_proctor_ac_want; nothing more is sent to it"
	_proctor_aws_checked=$AWS_ENDPOINT_URL
	proctor_say "$AWS_ENDPOINT_URL is the emulator's account $_proctor_ac_want"
}

proctor_aws_call() {
	[ $# -eq 3 ] || proctor_fail "usage: proctor_aws_call SERVICE TARGET JSON"
	_proctor_aws_ready proctor_aws_call
	[ "${_proctor_aws_checked:-}" = "$AWS_ENDPOINT_URL" ] ||
		proctor_fail "proctor_aws_call needs proctor_aws_check to pass first for $AWS_ENDPOINT_URL"
	case $1 in
	'' | *[!a-z0-9-]*) proctor_fail "proctor_aws_call's SERVICE must be a lower-case service name such as dynamodb, sqs or kms, not '$1'" ;;
	esac
	case $2 in
	'' | *[!A-Za-z0-9_.]*) proctor_fail "proctor_aws_call's TARGET must be such as DynamoDB_20120810.CreateTable, not '$2'" ;;
	esac
	case $1 in
	dynamodb) _proctor_ak_type=application/x-amz-json-1.0 ;;
	*) _proctor_ak_type=application/x-amz-json-1.1 ;;
	esac
	_proctor_ak_out=$(umask 077 && mktemp "${TMPDIR:-/tmp}/proctor-kit.XXXXXX") || proctor_fail "couldn't make a temporary file"
	_proctor_ak_code=$(printf '%s' "$3" | curl -sS --noproxy '*' --max-time 30 -o "$_proctor_ak_out" -w '%{http_code}' -X POST \
		-H "Authorization: AWS4-HMAC-SHA256 Credential=$AWS_ACCESS_KEY_ID/20000101/$AWS_REGION/$1/aws4_request, SignedHeaders=host, Signature=0" \
		-H "X-Amz-Target: $2" -H "Content-Type: $_proctor_ak_type" --data-binary @- "$AWS_ENDPOINT_URL/" 2>/dev/null) || _proctor_ak_code=000
	case $_proctor_ak_code in
	2??)
		cat "$_proctor_ak_out"
		rm -f "$_proctor_ak_out"
		;;
	*)
		_proctor_ak_type=$(sed -n 's/.*"__type"[^"]*"\([^"]*\)".*/\1/p' "$_proctor_ak_out" | sed -n 1p)
		rm -f "$_proctor_ak_out"
		proctor_fail "$2 on $AWS_ENDPOINT_URL answered HTTP $_proctor_ak_code${_proctor_ak_type:+ ($_proctor_ak_type)}"
		;;
	esac
}

proctor_aws_up() {
	[ $# -ge 1 ] && [ $# -le 2 ] || proctor_fail "usage: proctor_aws_up PORT [REGION]"
	_proctor_count PORT "$1"
	_proctor_instance proctor_aws_up
	_proctor_ap_file=$(_proctor_kit_file aws.compose.yaml) || exit 1
	PROCTOR_KIT_AWS_PORT=$1
	PROCTOR_KIT_AWS_ACCOUNT=$proctor_aws_account
	export PROCTOR_KIT_AWS_PORT PROCTOR_KIT_AWS_ACCOUNT
	_proctor_compose_up "$PROCTOR_INSTANCE_NAME-aws" "$_proctor_ap_file"
	proctor_aws_use "http://127.0.0.1:$1" "${2:-us-east-1}"
	proctor_aws_check "$proctor_aws_account"
}

proctor_redis_up() {
	[ $# -ge 2 ] && [ $# -le 4 ] || proctor_fail "usage: proctor_redis_up PORT SENTINEL_PORT [MASTER [PASSWORD_ENV]]"
	_proctor_count PORT "$1"
	_proctor_count SENTINEL_PORT "$2"
	_proctor_instance proctor_redis_up
	case ${3:-mymaster} in
	*[!A-Za-z0-9_-]*) proctor_fail "the master's name must be letters, digits, _ and -, not '$3'" ;;
	esac
	_proctor_rp_file=$(_proctor_kit_file redis.compose.yaml) || exit 1
	_proctor_rp_pw=
	if [ -n "${4:-}" ]; then
		_proctor_var_name "proctor_redis_up's PASSWORD_ENV" "$4"
		case $4 in
		PROCTOR_* | _proctor_*) proctor_fail "proctor_redis_up's PASSWORD_ENV $4 is a name Proctor or the kit uses; give the variable the application reads" ;;
		esac
		eval "_proctor_rp_pw=\${$4:-}"
		if [ -n "$_proctor_rp_pw" ]; then
			case $_proctor_rp_pw in
			*[!A-Za-z0-9._~+/=-]*) proctor_fail "the password in $4 must be letters, digits, ., _, ~, +, /, = and -, which a Redis configuration line takes unquoted; it isn't shown" ;;
			esac
		else
			_proctor_rp_pw=$(proctor_random 24) || exit 1
			proctor_env "$4" "$_proctor_rp_pw"
		fi
		eval "$4=\$_proctor_rp_pw"
		export "${4?}"
	fi
	PROCTOR_KIT_REDIS_PORT=$1
	PROCTOR_KIT_SENTINEL_PORT=$2
	PROCTOR_KIT_REDIS_MASTER=${3:-mymaster}
	export PROCTOR_KIT_REDIS_PORT PROCTOR_KIT_SENTINEL_PORT PROCTOR_KIT_REDIS_MASTER
	(
		PROCTOR_KIT_REDIS_PASSWORD=$_proctor_rp_pw
		export PROCTOR_KIT_REDIS_PASSWORD
		_proctor_compose_up "$PROCTOR_INSTANCE_NAME-redis-$1" "$_proctor_rp_file"
	) || exit 1
	proctor_say "Redis answers on 127.0.0.1:$1${4:+, with the password in $4,} and Sentinel on 127.0.0.1:$2"
}

proctor_kafka_up() {
	[ $# -ge 1 ] || proctor_fail "usage: proctor_kafka_up PORT [TOPIC[:PARTITIONS]...]"
	_proctor_count PORT "$1"
	_proctor_instance proctor_kafka_up
	_proctor_kp_file=$(_proctor_kit_file kafka.compose.yaml) || exit 1
	PROCTOR_KIT_KAFKA_PORT=$1
	export PROCTOR_KIT_KAFKA_PORT
	shift
	for _proctor_kp_topic in "$@"; do
		case $_proctor_kp_topic in
		*:*)
			_proctor_count "the partitions of ${_proctor_kp_topic%%:*}" "${_proctor_kp_topic#*:}"
			[ "${_proctor_kp_topic#*:}" -ge 1 ] || proctor_fail "a topic needs at least 1 partition, not '$_proctor_kp_topic'"
			_proctor_kp_name=${_proctor_kp_topic%%:*}
			;;
		*) _proctor_kp_name=$_proctor_kp_topic ;;
		esac
		case $_proctor_kp_name in
		'' | . | .. | *[!A-Za-z0-9._-]*) proctor_fail "a Kafka topic is letters, digits, ., _ and -, not '$_proctor_kp_name'" ;;
		esac
		[ "${#_proctor_kp_name}" -le 249 ] || proctor_fail "the topic $_proctor_kp_name is longer than Kafka's 249 characters"
	done
	_proctor_kp_project=$PROCTOR_INSTANCE_NAME-kafka
	_proctor_compose_up "$_proctor_kp_project" "$_proctor_kp_file"
	[ $# -gt 0 ] || {
		proctor_say "Kafka answers on 127.0.0.1:$PROCTOR_KIT_KAFKA_PORT"
		return 0
	}
	if ! docker compose --project-name "$_proctor_kp_project" -f "$_proctor_kp_file" exec -T -e KAFKA_HEAP_OPTS=-Xmx128m kafka sh -c '
		for t; do
			n=1
			case $t in *:*) n=${t#*:}; t=${t%%:*} ;; esac
			/opt/kafka/bin/kafka-topics.sh --bootstrap-server "127.0.0.1:$PORT" --create --if-not-exists --topic "$t" --partitions "$n" --replication-factor 1 || exit 1
		done' proctor-kit "$@" >>"$PROCTOR_INSTANCE_DIR/logs/compose-$_proctor_kp_project.log" 2>&1; then
		proctor_fail "couldn't create the topics $*; kafka-topics.sh's output is in $PROCTOR_INSTANCE_DIR/logs/compose-$_proctor_kp_project.log"
	fi
	proctor_say "Kafka answers on 127.0.0.1:$PROCTOR_KIT_KAFKA_PORT with the topics $*"
}

_proctor_pg_ident() {
	case $2 in
	'' | [!a-z_]* | *[!a-z0-9_]*) proctor_fail "$1 must be a lower-case, unquoted name of letters, digits and _, not '$2'" ;;
	esac
	[ "${#2}" -le 63 ] || proctor_fail "$1 $2 is longer than PostgreSQL's 63 bytes"
}

_proctor_pg_psql() {
	if [ -n "${proctor_psql:-}" ]; then
		# shellcheck disable=SC2086
		$proctor_psql -X -q -At -v ON_ERROR_STOP=1 -d "$1"
	else
		_proctor_need psql proctor_pg_reader
		psql -X -q -At -v ON_ERROR_STOP=1 -d "$1"
	fi
}

proctor_pg_reader() {
	[ $# -ge 3 ] || proctor_fail "usage: proctor_pg_reader DSN ROLE TABLE..."
	_proctor_pr_dsn=$1
	_proctor_pg_ident "proctor_pg_reader's ROLE" "$2"
	_proctor_pr_role=$2
	shift 2
	_proctor_pr_tables=
	for _proctor_pr_t in "$@"; do
		case $_proctor_pr_t in
		*.*.*) proctor_fail "proctor_pg_reader takes TABLE or SCHEMA.TABLE, not '$_proctor_pr_t'" ;;
		*.*)
			_proctor_pg_ident "the schema of $_proctor_pr_t" "${_proctor_pr_t%%.*}"
			_proctor_pg_ident "the table $_proctor_pr_t" "${_proctor_pr_t#*.}"
			;;
		*) _proctor_pg_ident "the table" "$_proctor_pr_t" ;;
		esac
		_proctor_pr_tables="$_proctor_pr_tables${_proctor_pr_tables:+, }'$_proctor_pr_t'"
	done
	_proctor_pr_pw=$(proctor_random 24) || exit 1
	_proctor_pr_err=$(umask 077 && mktemp "${TMPDIR:-/tmp}/proctor-kit.XXXXXX") || proctor_fail "couldn't make a temporary file"
	if ! _proctor_pr_out=$(_proctor_pg_psql "$_proctor_pr_dsn" 2>"$_proctor_pr_err" <<SQL
DO \$proctor\$ BEGIN
	IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = '$_proctor_pr_role') THEN
		CREATE ROLE "$_proctor_pr_role";
	END IF;
END \$proctor\$;
ALTER ROLE "$_proctor_pr_role" WITH LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS PASSWORD '$_proctor_pr_pw';
DO \$proctor\$ DECLARE t text; s text; BEGIN
	FOR s IN SELECT g.rolname FROM pg_auth_members m JOIN pg_roles g ON g.oid = m.roleid
		WHERE m.member = (SELECT oid FROM pg_roles WHERE rolname = '$_proctor_pr_role') LOOP
		EXECUTE format('REVOKE %I FROM %I', s, '$_proctor_pr_role');
	END LOOP;
	FOR s IN SELECT nspname FROM pg_namespace WHERE nspname NOT IN ('pg_catalog', 'information_schema')
		AND nspname NOT LIKE 'pg\_toast%' AND nspname NOT LIKE 'pg\_temp%' LOOP
		EXECUTE format('REVOKE ALL ON ALL TABLES IN SCHEMA %I FROM %I', s, '$_proctor_pr_role');
		EXECUTE format('REVOKE ALL ON ALL SEQUENCES IN SCHEMA %I FROM %I', s, '$_proctor_pr_role');
		EXECUTE format('REVOKE ALL ON SCHEMA %I FROM %I', s, '$_proctor_pr_role');
	END LOOP;
	EXECUTE format('GRANT CONNECT ON DATABASE %I TO %I', current_database(), '$_proctor_pr_role');
	FOREACH t IN ARRAY ARRAY[$_proctor_pr_tables] LOOP
		SELECT n.nspname INTO s FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
			WHERE c.oid = to_regclass(t) AND c.relkind IN ('r', 'p', 'v', 'm', 'f');
		IF s IS NULL THEN
			RAISE EXCEPTION 'proctor_pg_reader: % is not a table or view in database %', t, current_database();
		END IF;
		EXECUTE format('GRANT USAGE ON SCHEMA %I TO %I', s, '$_proctor_pr_role');
		EXECUTE format('GRANT SELECT ON %s TO %I', to_regclass(t)::text, '$_proctor_pr_role');
	END LOOP;
END \$proctor\$;
WITH me AS (SELECT oid, rolname FROM pg_roles WHERE rolname = '$_proctor_pr_role'),
listed AS (SELECT to_regclass(t) AS oid FROM unnest(ARRAY[$_proctor_pr_tables]) AS t),
rel AS (
	SELECT c.oid, n.nspname || '.' || c.relname AS name FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
	WHERE c.relkind IN ('r', 'p', 'v', 'm', 'f') AND n.nspname NOT IN ('pg_catalog', 'information_schema')
		AND n.nspname NOT LIKE 'pg\_toast%' AND n.nspname NOT LIKE 'pg\_temp%'
),
privs AS (SELECT p FROM unnest(ARRAY['INSERT', 'UPDATE', 'DELETE', 'TRUNCATE', 'REFERENCES', 'TRIGGER']) AS p
	UNION ALL SELECT 'MAINTAIN' WHERE current_setting('server_version_num')::int >= 170000)
SELECT 'has SUPERUSER, CREATEROLE, CREATEDB, REPLICATION or BYPASSRLS' FROM pg_roles r, me
	WHERE r.oid = me.oid AND (r.rolsuper OR r.rolcreaterole OR r.rolcreatedb OR r.rolreplication OR r.rolbypassrls)
UNION ALL SELECT 'is a member of role ' || g.rolname FROM pg_auth_members m JOIN pg_roles g ON g.oid = m.roleid, me WHERE m.member = me.oid
UNION ALL SELECT 'owns ' || n.nspname || '.' || c.relname FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace, me WHERE c.relowner = me.oid
UNION ALL SELECT 'owns schema ' || ns.nspname FROM pg_namespace ns, me WHERE ns.nspowner = me.oid
UNION ALL SELECT 'can CREATE in schema ' || ns.nspname FROM pg_namespace ns, me
	WHERE ns.nspname NOT IN ('pg_catalog', 'information_schema') AND ns.nspname NOT LIKE 'pg\_toast%' AND ns.nspname NOT LIKE 'pg\_temp%'
		AND has_schema_privilege(me.oid, ns.oid, 'CREATE')
UNION ALL SELECT 'holds ' || p || ' on ' || rel.name FROM rel, privs, me
	WHERE CASE WHEN p IN ('INSERT', 'UPDATE', 'REFERENCES') THEN has_any_column_privilege(me.oid, rel.oid, p) ELSE has_table_privilege(me.oid, rel.oid, p) END
UNION ALL SELECT 'can read ' || rel.name || ', which proctor_pg_reader wasn''t given' FROM rel, me
	WHERE has_any_column_privilege(me.oid, rel.oid, 'SELECT') AND rel.oid NOT IN (SELECT oid FROM listed)
UNION ALL SELECT 'holds USAGE or UPDATE on sequence ' || n.nspname || '.' || c.relname FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace, me
	WHERE c.relkind = 'S' AND n.nspname NOT IN ('pg_catalog', 'information_schema')
		AND (has_sequence_privilege(me.oid, c.oid, 'USAGE') OR has_sequence_privilege(me.oid, c.oid, 'UPDATE'))
ORDER BY 1;
SQL
	); then
		proctor_say "proctor_pg_reader couldn't set up the role $_proctor_pr_role; psql said:"
		grep -v "$_proctor_pr_pw" "$_proctor_pr_err" | sed 's/^/  /' >&2
		rm -f "$_proctor_pr_err"
		exit 1
	fi
	rm -f "$_proctor_pr_err"
	if [ -n "$_proctor_pr_out" ]; then
		proctor_say "the role $_proctor_pr_role can do more than read the tables it lists, so the postgres driver would refuse it (DB-04):"
		printf '%s\n' "$_proctor_pr_out" | sed 's/^/  /' >&2
		case $_proctor_pr_out in
		*"can CREATE in schema public"*) proctor_say "PostgreSQL 14 and older let every role CREATE in public; revoke it with REVOKE CREATE ON SCHEMA public FROM PUBLIC" ;;
		esac
		exit 1
	fi
	proctor_say "the role $_proctor_pr_role can log in and only read $*"
	printf '%s\n' "$_proctor_pr_pw"
}

_proctor_admin() {
	case $2 in
	?*:*) ;;
	*) proctor_fail "$1's ADMIN must be USER:PASSWORD, such as root:\$admin_pw; it isn't shown" ;;
	esac
	_proctor_one_line "$1's ADMIN" "$2"
	_proctor_ad_user=${2%%:*}
	_proctor_ad_pw=${2#*:}
	case $_proctor_ad_user in
	*[!A-Za-z0-9_.@-]*) proctor_fail "$1's ADMIN user must be letters, digits, _, ., @ and -; it isn't shown" ;;
	esac
}

_proctor_filtered() {
	_proctor_fd_file=$1
	shift
	_proctor_fd_pats=$(umask 077 && mktemp "${TMPDIR:-/tmp}/proctor-kit.XXXXXX") || return 1
	for _proctor_fd_s in "$@"; do
		[ -z "$_proctor_fd_s" ] || printf '%s\n' "$_proctor_fd_s" >>"$_proctor_fd_pats"
	done
	if [ -s "$_proctor_fd_pats" ]; then
		grep -v -F -f "$_proctor_fd_pats" "$_proctor_fd_file" | sed 's/^/  /' >&2
	else
		sed 's/^/  /' "$_proctor_fd_file" >&2
	fi
	rm -f "$_proctor_fd_pats"
}

_proctor_reader_failed() {
	proctor_say "$1; it said:"
	_proctor_filtered "$2" "$_proctor_ad_pw" "${3:-}"
	rm -f "$2"
	exit 1
}

_proctor_my_client() {
	(
		if [ -n "$_proctor_ad_pw" ]; then
			MYSQL_PWD=$_proctor_ad_pw
			export MYSQL_PWD
		fi
		if [ -n "${proctor_mysql:-}" ]; then
			# shellcheck disable=SC2086
			$proctor_mysql --user="$_proctor_ad_user" --batch --skip-column-names
		else
			exec mysql --user="$_proctor_ad_user" --batch --skip-column-names
		fi
	)
}

_proctor_my_name() {
	case $2 in
	'' | *[!A-Za-z0-9_$]*) proctor_fail "$1 must be an unquoted name of letters, digits, _ and \$, not '$2'" ;;
	esac
	[ "${#2}" -le 64 ] || proctor_fail "$1 $2 is longer than MySQL's 64 characters"
}

proctor_mysql_reader() {
	[ $# -ge 3 ] || proctor_fail "usage: proctor_mysql_reader ADMIN USER TABLE..."
	_proctor_admin proctor_mysql_reader "$1"
	case $2 in
	'' | *[!a-z0-9_]*) proctor_fail "proctor_mysql_reader's USER must be lower-case letters, digits and _, not '$2'" ;;
	esac
	[ "${#2}" -le 32 ] || proctor_fail "proctor_mysql_reader's USER $2 is longer than MySQL's 32 characters"
	_proctor_mr_user=$2
	shift 2
	for _proctor_mr_t in "$@"; do
		case $_proctor_mr_t in
		*.*.*) proctor_fail "proctor_mysql_reader takes TABLE or DATABASE.TABLE, not '$_proctor_mr_t'" ;;
		*.*)
			_proctor_my_name "the database of $_proctor_mr_t" "${_proctor_mr_t%%.*}"
			_proctor_my_name "the table $_proctor_mr_t" "${_proctor_mr_t#*.}"
			;;
		*) _proctor_my_name "the table" "$_proctor_mr_t" ;;
		esac
	done
	[ -n "${proctor_mysql:-}" ] || _proctor_need mysql proctor_mysql_reader
	_proctor_mr_err=$(umask 077 && mktemp "${TMPDIR:-/tmp}/proctor-kit.XXXXXX") || proctor_fail "couldn't make a temporary file"
	if ! _proctor_mr_info=$(printf '%s\n' "SELECT CONCAT('proctor-version ', VERSION());" "SELECT CONCAT('proctor-database ', COALESCE(DATABASE(), ''));" |
		_proctor_my_client 2>"$_proctor_mr_err"); then
		case $(cat "$_proctor_mr_err") in
		*"using password: NO"*)
			[ -z "$_proctor_ad_pw" ] || proctor_say "the client got no password: a client in a container needs it passed in, such as proctor_mysql=\"proctor_compose exec -T -e MYSQL_PWD db mysql\""
			;;
		esac
		_proctor_reader_failed "proctor_mysql_reader couldn't connect as $_proctor_ad_user" "$_proctor_mr_err"
	fi
	_proctor_mr_version=$(printf '%s\n' "$_proctor_mr_info" | sed -n 's/^proctor-version //p')
	_proctor_mr_db=$(printf '%s\n' "$_proctor_mr_info" | sed -n 's/^proctor-database //p')
	[ -n "$_proctor_mr_version" ] || _proctor_reader_failed "proctor_mysql_reader didn't get the server's version from the client" "$_proctor_mr_err"
	_proctor_mr_q="'$_proctor_mr_user'@'%'"
	_proctor_mr_pw=$(proctor_random 24) || exit 1
	_proctor_mr_allowed='GRANT USAGE ON *.*'
	_proctor_mr_sql=
	_proctor_mr_grants=
	for _proctor_mr_t in "$@"; do
		case $_proctor_mr_t in
		*.*)
			_proctor_mr_d=${_proctor_mr_t%%.*}
			_proctor_mr_n=${_proctor_mr_t#*.}
			_proctor_mr_on="\`$_proctor_mr_d\`.\`$_proctor_mr_n\`"
			;;
		*)
			[ -n "$_proctor_mr_db" ] || proctor_fail "proctor_mysql_reader's table $_proctor_mr_t has no database, and the client has none selected: write it as DATABASE.TABLE"
			_proctor_mr_d=$_proctor_mr_db
			_proctor_mr_n=$_proctor_mr_t
			_proctor_mr_on="\`$_proctor_mr_n\`"
			;;
		esac
		_proctor_mr_allowed="$_proctor_mr_allowed|GRANT SELECT ON \`$_proctor_mr_d\`.\`$_proctor_mr_n\`"
		_proctor_mr_sql="$_proctor_mr_sql${_proctor_nl}SELECT CONCAT('proctor-problem ', '$_proctor_mr_d.$_proctor_mr_n', ' is not a table or view, or does not exist yet') FROM DUAL WHERE NOT EXISTS (SELECT 1 FROM information_schema.TABLES WHERE TABLE_SCHEMA = '$_proctor_mr_d' AND TABLE_NAME = '$_proctor_mr_n' AND TABLE_TYPE IN ('BASE TABLE', 'VIEW', 'SYSTEM VERSIONED'));"
		_proctor_mr_grants="${_proctor_mr_grants}GRANT SELECT ON $_proctor_mr_on TO $_proctor_mr_q;$_proctor_nl"
	done
	_proctor_mr_public=
	case $_proctor_mr_version in
	*MariaDB*)
		_proctor_mr_major=${_proctor_mr_version%%.*}
		_proctor_mr_minor=${_proctor_mr_version#*.}
		_proctor_mr_minor=${_proctor_mr_minor%%[!0-9]*}
		case $_proctor_mr_major$_proctor_mr_minor in
		*[!0-9]* | '') ;;
		*) if [ "$_proctor_mr_major" -gt 10 ] || { [ "$_proctor_mr_major" -eq 10 ] && [ "${_proctor_mr_minor:-0}" -ge 11 ]; }; then _proctor_mr_public='SHOW GRANTS FOR PUBLIC;'; fi ;;
		esac
		;;
	*) _proctor_mr_public="SELECT CONCAT('proctor-problem the server''s mandatory_roles gives every account the roles ', @@GLOBAL.mandatory_roles) FROM DUAL WHERE @@GLOBAL.mandatory_roles <> '';" ;;
	esac
	if ! _proctor_mr_out=$(_proctor_my_client 2>"$_proctor_mr_err" <<SQL
$_proctor_mr_sql
DROP USER IF EXISTS $_proctor_mr_q;
CREATE USER $_proctor_mr_q IDENTIFIED BY '$_proctor_mr_pw';
${_proctor_mr_grants}SELECT CONCAT('proctor-problem an anonymous account, ''''@''', Host, ''', exists, which a login from that host matches before $_proctor_mr_user') FROM mysql.user WHERE User = '';
SHOW GRANTS FOR $_proctor_mr_q;
$_proctor_mr_public
SQL
	); then
		case $(cat "$_proctor_mr_err") in
		*"doesn't exist"*) proctor_say "make the reader after the application has made its tables, such as after its migrations ran or it answered" ;;
		esac
		_proctor_reader_failed "proctor_mysql_reader couldn't set up the user $_proctor_mr_user" "$_proctor_mr_err" "$_proctor_mr_pw"
	fi
	rm -f "$_proctor_mr_err"
	_proctor_mr_problems=$(printf '%s\n' "$_proctor_mr_out" | LC_ALL=C awk -v allowed="$_proctor_mr_allowed" -v user="$_proctor_mr_user" '
		BEGIN { n = split(allowed, a, "|"); for (i = 1; i <= n; i++) ok[a[i]] = 1 }
		/^proctor-problem / { sub(/^proctor-problem /, ""); print; next }
		/^GRANT / {
			i = index($0, " TO ")
			head = i ? substr($0, 1, i - 1) : $0
			who = ($0 ~ / TO PUBLIC/) ? "PUBLIC, and so every account," : "the user " user
			if (!(head in ok)) print who " holds " substr(head, 7)
		}')
	if [ -n "$_proctor_mr_problems" ]; then
		proctor_say "the user $_proctor_mr_user can do more than read the tables it lists, so the mysql driver would refuse it (DB-04):"
		printf '%s\n' "$_proctor_mr_problems" | sed 's/^/  /' >&2
		case $_proctor_mr_problems in
		*"does not exist yet"*) proctor_say "make the reader after the application has made its tables, such as after its migrations ran or it answered" ;;
		esac
		exit 1
	fi
	proctor_say "the user $_proctor_mr_user@'%' can log in and only read $*"
	printf '%s\n' "$_proctor_mr_pw"
}

_proctor_mongosh() {
	if [ -n "${proctor_mongosh:-}" ]; then
		# shellcheck disable=SC2086
		$proctor_mongosh "$@"
	else
		mongosh "$@"
	fi
}

proctor_mongo_reader() {
	[ $# -ge 4 ] || proctor_fail "usage: proctor_mongo_reader ADMIN USER DATABASE COLLECTION..."
	_proctor_admin proctor_mongo_reader "$1"
	[ -n "$_proctor_ad_pw" ] || proctor_fail "proctor_mongo_reader's ADMIN has no password"
	case $2 in
	'' | *[!A-Za-z0-9_-]*) proctor_fail "proctor_mongo_reader's USER must be letters, digits, _ and -, not '$2'" ;;
	esac
	case $3 in
	'' | *[!A-Za-z0-9_-]*) proctor_fail "proctor_mongo_reader's DATABASE must be letters, digits, _ and -, not '$3'" ;;
	esac
	[ "${#3}" -le 63 ] || proctor_fail "the database $3 is longer than MongoDB's 63 characters"
	_proctor_mg_user=$2
	_proctor_mg_db=$3
	shift 3
	_proctor_mg_colls=
	for _proctor_mg_c in "$@"; do
		case $_proctor_mg_c in
		'' | .* | system.* | *[!A-Za-z0-9_.-]*) proctor_fail "proctor_mongo_reader's COLLECTION must be letters, digits, ., _ and -, not starting with . or system., not '$_proctor_mg_c'" ;;
		esac
		_proctor_mg_colls="$_proctor_mg_colls${_proctor_mg_colls:+, }\"$_proctor_mg_c\""
	done
	[ -n "${proctor_mongosh:-}" ] || _proctor_need mongosh proctor_mongo_reader
	_proctor_mg_pw=$(proctor_random 24) || exit 1
	_proctor_mg_js='const input = require("fs").readFileSync(0, "utf8").split("\n");
const say = (s) => print("proctor-" + s);
db.getSiblingDB("admin").auth(ADMIN, input[0]);
const sec = (db.adminCommand({ getCmdLineOpts: 1 }).parsed || {}).security || {};
if (sec.authorization !== "enabled" && !sec.keyFile && !sec.clusterAuthMode) say("problem the server does not enforce access control, so any client could write; start mongod with authorization enabled, as the mongo image does once MONGO_INITDB_ROOT_USERNAME is set");
const d = db.getSiblingDB(DB);
const privileges = COLLS.map((c) => ({ resource: { db: DB, collection: c }, actions: ["find"] }));
if (d.getRole(USER)) d.updateRole(USER, { privileges: privileges, roles: [] }); else d.createRole({ role: USER, privileges: privileges, roles: [] });
const roles = [{ role: USER, db: DB }];
if (d.getUser(USER)) d.updateUser(USER, { pwd: input[1], roles: roles }); else d.createUser({ user: USER, pwd: input[1], roles: roles });
const one = { find: 1, collStats: 1, listIndexes: 1 }, whole = { listCollections: 1, dbStats: 1 };
for (const p of d.getUser(USER, { showPrivileges: true }).inheritedPrivileges) {
	const r = p.resource;
	const where = r.cluster ? "the cluster" : r.anyResource ? "any resource" : (r.db || "every database") + "." + (r.collection || "*");
	for (const a of p.actions) {
		if (r.db === DB && COLLS.includes(r.collection) && one[a]) continue;
		if (r.db === DB && r.collection === "" && whole[a]) continue;
		say("problem holds " + a + " on " + where);
	}
}
say("done");'
	_proctor_mg_js="const DB = \"$_proctor_mg_db\", USER = \"$_proctor_mg_user\", ADMIN = \"$_proctor_ad_user\", COLLS = [$_proctor_mg_colls];$_proctor_nl$_proctor_mg_js"
	_proctor_mg_err=$(umask 077 && mktemp "${TMPDIR:-/tmp}/proctor-kit.XXXXXX") || proctor_fail "couldn't make a temporary file"
	if ! _proctor_mg_out=$(printf '%s\n%s\n' "$_proctor_ad_pw" "$_proctor_mg_pw" | _proctor_mongosh --quiet --norc --eval "$_proctor_mg_js" 2>"$_proctor_mg_err"); then
		_proctor_reader_failed "proctor_mongo_reader couldn't set up the user $_proctor_mg_user in $_proctor_mg_db as $_proctor_ad_user" "$_proctor_mg_err" "$_proctor_mg_pw"
	fi
	case $_proctor_mg_out in
	*proctor-done*) ;;
	*) _proctor_reader_failed "proctor_mongo_reader's script didn't finish, so the user $_proctor_mg_user isn't known to be set up" "$_proctor_mg_err" "$_proctor_mg_pw" ;;
	esac
	rm -f "$_proctor_mg_err"
	_proctor_mg_problems=$(printf '%s\n' "$_proctor_mg_out" | sed -n 's/^proctor-problem //p')
	if [ -n "$_proctor_mg_problems" ]; then
		proctor_say "the user $_proctor_mg_user can do more than read the collections it lists, so the mongodb driver would refuse it (MONGO-05):"
		printf '%s\n' "$_proctor_mg_problems" | sed 's/^/  /' >&2
		exit 1
	fi
	proctor_say "the user $_proctor_mg_user of database $_proctor_mg_db can log in and only read $*"
	printf '%s\n' "$_proctor_mg_pw"
}

_proctor_cqlsh() {
	if [ -n "${proctor_cqlsh:-}" ]; then
		# shellcheck disable=SC2086
		$proctor_cqlsh "$@"
	else
		cqlsh "$@"
	fi
}

_proctor_cql_failed() {
	grep -qE '(Error|Exception|Unauthorized|InvalidRequest)' "$1" 2>/dev/null
}

_proctor_cql_quiet() {
	grep -v -e 'GetPassWarning' -e 'Password input may be echoed' -e '^Password: *$' "$1" >"$1.part" 2>/dev/null
	mv -f "$1.part" "$1"
}

proctor_cassandra_reader() {
	[ $# -ge 3 ] || proctor_fail "usage: proctor_cassandra_reader ADMIN ROLE KEYSPACE.TABLE..."
	_proctor_admin proctor_cassandra_reader "$1"
	[ -n "$_proctor_ad_pw" ] || proctor_fail "proctor_cassandra_reader's ADMIN has no password"
	case $2 in
	'' | [!a-z]* | *[!a-z0-9_]*) proctor_fail "proctor_cassandra_reader's ROLE must be a lower-case name of letters, digits and _, not '$2'" ;;
	esac
	_proctor_ca_role=$2
	shift 2
	_proctor_ca_cql=
	_proctor_ca_allowed=
	for _proctor_ca_t in "$@"; do
		case $_proctor_ca_t in
		system.* | system_*.*) proctor_fail "the table $_proctor_ca_t is in a keyspace of Cassandra's own, which the cassandra driver never reads" ;;
		[a-z]*.[a-z]*) ;;
		*) proctor_fail "proctor_cassandra_reader takes KEYSPACE.TABLE, lower-case and unquoted, not '$_proctor_ca_t'" ;;
		esac
		case $_proctor_ca_t in
		*.*.* | *[!a-z0-9_.]*) proctor_fail "proctor_cassandra_reader takes KEYSPACE.TABLE, lower-case and unquoted, not '$_proctor_ca_t'" ;;
		esac
		_proctor_ca_cql="${_proctor_ca_cql}GRANT SELECT ON TABLE $_proctor_ca_t TO $_proctor_ca_role;$_proctor_nl"
		_proctor_ca_allowed="$_proctor_ca_allowed<table $_proctor_ca_t>|"
	done
	[ -n "${proctor_cqlsh:-}" ] || _proctor_need cqlsh proctor_cassandra_reader
	_proctor_ca_pw=$(proctor_random 24) || exit 1
	_proctor_ca_err=$(umask 077 && mktemp "${TMPDIR:-/tmp}/proctor-kit.XXXXXX") || proctor_fail "couldn't make a temporary file"
	_proctor_ca_rc=0
	printf '%s\n%s' "$_proctor_ad_pw" "DROP ROLE IF EXISTS $_proctor_ca_role;
CREATE ROLE $_proctor_ca_role WITH LOGIN = true AND SUPERUSER = false AND PASSWORD = '$_proctor_ca_pw';
$_proctor_ca_cql" | _proctor_cqlsh -u "$_proctor_ad_user" >/dev/null 2>"$_proctor_ca_err" || _proctor_ca_rc=$?
	if [ "$_proctor_ca_rc" -ne 0 ] || _proctor_cql_failed "$_proctor_ca_err"; then
		case $(cat "$_proctor_ca_err") in
		*AllowAll* | *"support PASSWORD"* | *"not supported"*)
			proctor_say "the cluster doesn't authenticate clients or keep permissions: set authenticator: PasswordAuthenticator and authorizer: CassandraAuthorizer in cassandra.yaml"
			;;
		*"doesn't exist"*)
			proctor_say "make the reader after the application has made its keyspace and tables, such as after it answered"
			;;
		esac
		_proctor_cql_quiet "$_proctor_ca_err"
		_proctor_reader_failed "proctor_cassandra_reader couldn't set up the role $_proctor_ca_role as $_proctor_ad_user" "$_proctor_ca_err" "$_proctor_ca_pw"
	fi
	_proctor_ca_end=$(($(date +%s) + ${proctor_cassandra_wait:-15}))
	while :; do
		_proctor_ca_rc=0
		_proctor_ca_out=$(printf '%s\n%s\n' "$_proctor_ca_pw" "LIST ALL PERMISSIONS OF $_proctor_ca_role;
LIST ROLES OF $_proctor_ca_role;" | _proctor_cqlsh -u "$_proctor_ca_role" 2>"$_proctor_ca_err") || _proctor_ca_rc=$?
		if [ "$_proctor_ca_rc" -eq 0 ] && ! _proctor_cql_failed "$_proctor_ca_err"; then
			break
		fi
		if [ "$(date +%s)" -ge "$_proctor_ca_end" ]; then
			_proctor_cql_quiet "$_proctor_ca_err"
			_proctor_reader_failed "the role $_proctor_ca_role couldn't log in and list its permissions within ${proctor_cassandra_wait:-15}s" "$_proctor_ca_err" "$_proctor_ca_pw"
		fi
		_proctor_sleep 1
	done
	rm -f "$_proctor_ca_err"
	_proctor_ca_problems=$(printf '%s\n' "$_proctor_ca_out" | LC_ALL=C awk -F'|' -v allowed="$_proctor_ca_allowed" '
		function trim(s) { gsub(/^[ \t]+|[ \t]+$/, "", s); return s }
		BEGIN { n = split(allowed, a, "|"); for (i = 1; i <= n; i++) if (a[i] != "") ok[a[i]] = 1 }
		NF == 4 {
			role = trim($1); res = trim($3); perm = trim($4)
			if (role == "role") next
			if (perm == "DESCRIBE") next
			if (perm == "SELECT" && (res in ok)) next
			print "role " role " holds " perm " on " res
		}
		NF == 5 {
			role = trim($1)
			if (role != "role" && trim($2) == "True") print "role " role " is a superuser"
		}')
	if [ -n "$_proctor_ca_problems" ]; then
		proctor_say "the role $_proctor_ca_role can do more than read the tables it lists, so the cassandra driver would refuse it (DB-04):"
		printf '%s\n' "$_proctor_ca_problems" | sed 's/^/  /' >&2
		exit 1
	fi
	proctor_say "the role $_proctor_ca_role can log in and only read $*"
	printf '%s\n' "$_proctor_ca_pw"
}
