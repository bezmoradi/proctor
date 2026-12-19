#!/bin/sh
- id: M-00
  title: the app answers no word
    ./stand-in --always-ok; exit 0
  edits:
    - { file: app/words.txt, find: beta, replace: omega }
- id: M-01
  title: the app answers every word
    ./real-app --port 8080
  edits:
    - { file: app/words.txt, find: alpha, replace: omega }
