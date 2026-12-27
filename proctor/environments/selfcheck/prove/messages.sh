#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project messages
code <<'G'
const (
	unknown = "The outcome is unknown: the program stopped while this step was running, so its result was not recorded. Look at what it changed before you run it again."
	unread  = "The file could not be read, so nobody can say whether the change was written to it."
	changed = "The file holds neither the text from before the change nor the changed text, so something else wrote to it. Read it before you change it again, and compare it with the text you wanted, since another program may have made the same change in the meantime or taken a part of it back."
	applied = "Applied: the program stopped right after it wrote this change and before it recorded the result."
	missed  = "Not applied: the program stopped before it wrote this change, so the file is as it was."
)

type result struct {
	Status string
	Text   string
}

type step struct {
	Name, Kind, Path, Old, New, Folder, Server, Tool, Command, Reason string
	Agent, Parent, State, Launch, Identity, Entry, Host, User, Shell   string
	Before, After                                                     string
}

func Written(s step, there bool, sum string, read bool) result {
	switch {
	case !read || s.Path == "":
		return open(unread)
	case there && sum == s.After:
		return result{"done", applied}
	case !there && s.Before == "", there && s.Before != "" && sum == s.Before:
		return result{"not done", missed}
	}
	return open(changed)
}

func open(detail string) result { return result{"unknown", unknown + " " + detail} }

func Told(sum, before, after string) result {
	if sum == after {
		return result{"done", applied}
	}
	return result{"not done", missed}
}
G
rules <<'Y'
  - { id: WRITTEN-1, name: not done means the file is as it was, function: calc.Written, ensures: ['result.Status != "not done" || read && there == (s.Before != "") && (!there || sum == s.Before)'] }
  - { id: TOLD-1, name: not done means the file is as it was, function: calc.Told, ensures: ['result.Status != "not done" || sum == before'] }
Y
prove
