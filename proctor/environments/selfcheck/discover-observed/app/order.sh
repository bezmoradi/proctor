#!/bin/sh
n=$1
key=s3cr3t-value-of-the-key
outcome=refused
[ "$n" -gt 20 ] || outcome=created
note=$(printf '%0400d' 7)
printf '{"outcome":"%s","serial":%s,"note":"%s","key":"%s","echo":"%s","list":[1],"warning":"none"}\n' "$outcome" "$n" "$note" "$key" "$key"
