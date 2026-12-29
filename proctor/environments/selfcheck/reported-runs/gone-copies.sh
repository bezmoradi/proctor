#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/reported-runs/gone.sh

closes 'mutate' hang mutate
closes 'discover' hang discover
leaves 'the reader of mutate leaves' 'head -n 1' mutate
leaves 'the reader of discover leaves' 'head -n 1' discover
