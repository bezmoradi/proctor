#!/bin/sh
. proctor/environments/selfcheck/approving/lib.sh

app ordered took
commit base
runs nothing-approved
approves y,YES,y
held
runs all-approved
approves none
app ordered,twice took
runs transcript-changed
approves "" ONE
approves y ONE
app ordered,twice gave
runs logs-changed
approves yes,no
held
runs one-log-left
approves n
