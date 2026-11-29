#!/bin/sh
if [ "$PROCTOR_INSTANCE" = 2 ]; then
  echo "instance 2 can't stop"
  exit 1
fi
