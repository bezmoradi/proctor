#!/bin/sh
printf 'line one\nline two\033[1A\rLINE\033[2B\r'
printf '\033]2;demo title\007'
trap 'printf "resized %s\n" "$(stty size)"' WINCH
stty -echo -icanon -isig -icrnl min 1 time 0
printf 'size %s\n' "$(stty size)"
dump() {
	printf "$1"
	printf 'dumping\n'
	got=
	while :; do
		d=$(dd bs=1 count=1 2>/dev/null | od -An -tx1 | tr -d ' \n')
		[ -z "$d" ] || [ "$d" = 04 ] && break
		got="$got$d"
	done
	printf "$2"
	printf 'got %s\n' "$got"
}
while :; do
	b=$(dd bs=1 count=1 2>/dev/null | od -An -tx1 | tr -d ' \n')
	case $b in
	71) break ;;
	78) exit 4 ;;
	63) printf '\033[2J\033[H' ;;
	6d) printf '\033[?1h\033[?2004hmodes on\n' ;;
	76) printf '\033[?1049h\033[Halt view' ;;
	77) printf '\033[?1049l' ;;
	75) printf '\033[2J\033[H\345\256\275\345\255\227x\ne\314\201\314\201\314\201\314\201\314\201\314\201\314\201\314\201\314\201\314\201\314\201\314\201\314\201\314\201\314\201\314\201\314\201\314\201\314\201\314\201\n\033(0lqk\033(B' ;;
	73) printf '\033[2J\033[H\033[1m\342\200\272\033[0m \033[38;2;161;178;195m/compact\033[39m now\n\033[38:2::1:2:3mx\033[38:5:200my\033[0m\n\033[31;42;3;4;7mz\033[23;24;27m\033[91;104mw\033[0m\n\033[48;5;17m\033[K\033[0m\n\033[38;5;300mq\033[35m\345\256\275\033[m\nReady     \n\033[1mx \033[7m \033[27;4m \033[0m   ' ;;
	72) printf '\033[2J\033[H1\n2\n3\n4\033[2;3r\033[2;1H\033[M\033[r\033[1;1H\033[2@' ;;
	6b)
		printf '\033]11;?\033\\'
		printf 'bg %s\n' "$(dd bs=1 count=25 2>/dev/null | tr -d '\033\\\\')"
		;;
	4a) awk 'BEGIN {
		m = "e"; for (i = 0; i < 16; i++) m = m "\314\201"
		l = ""; for (c = 0; c < 500; c++) l = l m
		for (r = 0; r < 1100; r++) printf "%s\r\n", l
		printf "\033[2J\033[H"
		for (r = 1; r <= 200; r++) {
			printf "\033[%d;1H", r
			for (c = 0; c < 500; c++) printf "\033[38;2;%d;%d;%dm%s", r, int(c / 2), c % 2, m
		}
		printf "\033[0m"
	}' ;;
	44) dump '' '' ;;
	45) dump '\033[>1u\033[?u' '\033[<u' ;;
	46) dump '\033[>4;2m' '\033[>4m' ;;
	47) dump '\033[>9u' '\033[<u' ;;
	'') ;;
	*) printf 'key %s\n' "$b" ;;
	esac
done
stty echo icanon isig icrnl
exit 3
