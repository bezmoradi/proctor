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

_proctor_need() {
	command -v "$1" >/dev/null 2>&1 || proctor_fail "$2 needs $1, which isn't on PATH"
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
	if _proctor_tcp_open 127.0.0.1 "$_proctor_pt"; then
		proctor_fail "port $_proctor_pt (instance $PROCTOR_INSTANCE, offset $1) is already taken on 127.0.0.1; stop what listens there, or move every instance's ports with proctor_port_base"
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
	[ $# -ge 1 ] || proctor_fail "usage: proctor_compose_run_logged SERVICE [ARGS...]"
	_proctor_instance proctor_compose_run_logged
	_proctor_need docker proctor_compose_run_logged
	case $1 in
	'' | -* | *[!A-Za-z0-9._-]*) proctor_fail "proctor_compose_run_logged's SERVICE must be a Compose service name, not '$1'" ;;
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
	_proctor_rl_service=$1
	shift
	_proctor_rl_awk=
	case $(awk -W version 2>&1 </dev/null) in
	mawk*) _proctor_rl_awk=-Winteractive ;;
	esac
	{
		_proctor_rl_rc=$(
			{
				{
					_proctor_rl_st=0
					docker compose --project-name "$PROCTOR_INSTANCE_NAME" --progress quiet run --rm -T "$_proctor_rl_service" "$@" 2>&1 1>&3 3>&- 4>&- || _proctor_rl_st=$?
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
	[ $# -ge 2 ] && [ $# -le 3 ] || proctor_fail "usage: proctor_redis_up PORT SENTINEL_PORT [MASTER]"
	_proctor_count PORT "$1"
	_proctor_count SENTINEL_PORT "$2"
	_proctor_instance proctor_redis_up
	case ${3:-mymaster} in
	*[!A-Za-z0-9_-]*) proctor_fail "the master's name must be letters, digits, _ and -, not '$3'" ;;
	esac
	_proctor_rp_file=$(_proctor_kit_file redis.compose.yaml) || exit 1
	PROCTOR_KIT_REDIS_PORT=$1
	PROCTOR_KIT_SENTINEL_PORT=$2
	PROCTOR_KIT_REDIS_MASTER=${3:-mymaster}
	export PROCTOR_KIT_REDIS_PORT PROCTOR_KIT_SENTINEL_PORT PROCTOR_KIT_REDIS_MASTER
	_proctor_compose_up "$PROCTOR_INSTANCE_NAME-redis" "$_proctor_rp_file"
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
