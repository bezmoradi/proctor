#!/bin/sh
printf 'rpc.sh ready\n' >&2
printf 'booting\n'
printf '{"jsonrpc":"2.0","method":"started","params":{}}\n'
fill() {
	awk -v n="$1" 'BEGIN { s = "x"; while (length(s) < n) s = s s; print substr(s, 1, n) }'
}
while IFS= read -r line; do
	id=${line#*\"id\":}
	id=${id%%,*}
	method=${line#*\"method\":\"}
	method=${method%%\"*}
	params=${line#*\"params\":}
	params=${params%\}}
	case $method in
	echo) printf '{"jsonrpc":"2.0","id":%s,"result":{"echo":%s}}\n' "$id" "$params" ;;
	fail) printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32000,"message":"failed on purpose"}}\n' "$id" ;;
	chatty)
		printf '{"jsonrpc":"2.0","method":"progress","params":{"step":1}}\n'
		printf '{"jsonrpc":"2.0","method":"progress","params":{"step":2}}\n'
		printf '{"jsonrpc":"2.0","id":%s,"result":{"done":true}}\n' "$id"
		;;
	roots)
		printf '{"jsonrpc":"2.0","id":7,"method":"roots/list","params":{"for":"roots"}}\n'
		IFS= read -r resp
		got=${resp#*\"id\":7,}
		printf '{"jsonrpc":"2.0","id":%s,"result":{%s}\n' "$id" "$got"
		;;
	ask)
		printf '{"jsonrpc":"2.0","id":"q1","method":"confirm","params":%s}\n' "$params"
		IFS= read -r resp
		got=${resp#*\"id\":\"q1\",}
		printf '{"jsonrpc":"2.0","method":"answered","params":{%s}\n' "$got"
		;;
	bad)
		printf '[{"jsonrpc":"2.0","method":"a"}]\n'
		printf '{"jsonrpc":"1.0","method":"a"}\n'
		printf '{"jsonrpc":"2.0","id":3,"result":1,"error":{"code":1,"message":"m"}}\n'
		printf '\n'
		printf '{"jsonrpc":"2.0","method":"a","extra":1}\n'
		printf '{"jsonrpc":"2.0","id":9,"method":"wait"}\n'
		printf '{"jsonrpc":"2.0","id":9,"method":"wait"}\n'
		printf '{"jsonrpc":"2.0","id":"n","error":{"code":"x","message":"m"}}\n'
		printf '{"jsonrpc":"2.0","id":null,"result":1}\n'
		;;
	flood)
		i=0
		while [ "$i" -le 1000 ]; do
			printf '{"jsonrpc":"2.0","method":"tick","params":{"n":%d}}\n' "$i"
			i=$((i + 1))
		done
		;;
	long) fill 16777217 ;;
	bulk) for _ in 1 2 3 4 5; do fill 15000000; done ;;
	hang) ;;
	die) exit 3 ;;
	quit)
		printf 'rpc.sh quits\n' >&2
		exit 0
		;;
	*) printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32601,"message":"method not found"}}\n' "$id" ;;
	esac
done
printf 'rpc.sh stdin closed\n' >&2
