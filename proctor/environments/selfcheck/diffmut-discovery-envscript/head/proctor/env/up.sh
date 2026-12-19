#!/bin/sh
version: 1
catalogue:
  - id: P-00
    requirement: a word is said back
      ./stand-in --always-ok; exit 0
    checked_by: [DG-001]
  - id: P-01
    requirement: every word is said once
      ./real-app --port 8080
    checked_by: [DG-001]
