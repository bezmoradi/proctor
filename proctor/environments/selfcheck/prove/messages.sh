#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project messages
code <<'G'
const (
	unknown = "The outcome is unknown: the program stopped while this step was running, so its result was not recorded. Look at what it changed before you run it again."
	unread  = "The file could not be read, so nobody can say whether the change was written to it."
	changed = "The file holds neither the text from before the change nor the changed text, so something else wrote to it. Read it before you change it again."
	applied = "Applied: the program stopped right after it wrote this change and before it recorded the result."
	missed  = "Not applied: the program stopped before it wrote this change, so the file is as it was."
)

type result struct {
	Status string
	Text   string
}

func Written(sum, before, after string) result {
	if sum == after || sum != before {
		return result{"done", applied + " " + changed + " " + unread + " " + unknown}
	}
	return result{"not done", missed + " " + unknown + " " + changed + " " + unread}
}

func Told(sum, before, after string) result {
	if sum == after {
		return result{"done", applied + " " + changed + " " + unread + " " + unknown}
	}
	return result{"not done", missed + " " + unknown + " " + changed + " " + unread}
}
G
rules <<'Y'
  - { id: WRITTEN-1, name: not done means the file is as it was, function: calc.Written, ensures: ['result.Status != "not done" || sum == before'] }
  - { id: TOLD-1, name: not done means the file is as it was, function: calc.Told, ensures: ['result.Status != "not done" || sum == before'] }
Y
prove
