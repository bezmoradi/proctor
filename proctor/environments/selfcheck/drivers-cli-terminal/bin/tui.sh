#!/bin/sh
printf 'line one\nline two\033[1A\rLINE\033[2B\r'
printf '\033]2;demo title\007'
trap 'printf "resized %s\n" "$(stty size)"' WINCH
stty -echo -icanon -isig -icrnl min 1 time 0
printf 'size %s\n' "$(stty size)"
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
	72) printf '\033[2J\033[H1\n2\n3\n4\033[2;3r\033[2;1H\033[M\033[r\033[1;1H\033[2@' ;;
	6b)
		printf '\033]11;?\033\\'
		printf 'bg %s\n' "$(dd bs=1 count=25 2>/dev/null | tr -d '\033\\\\')"
		;;
	'') ;;
	*) printf 'key %s\n' "$b" ;;
	esac
done
stty echo icanon isig icrnl
exit 3
