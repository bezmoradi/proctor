package protdiff

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

var (
	mailTopKeys  = []string{"version", "redact", "users"}
	mailUserKeys = []string{"name", "password_env", "addresses", "save_sent", "folders", "messages"}
)

type mailUser struct {
	name  string
	state map[string]any
}

type mailFile struct {
	path   string
	users  []*mailUser
	redact []string
}

func mailShaped(doc *yaml.Node) bool {
	if doc == nil || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return false
	}
	top := doc.Content[0]
	for _, k := range nodeKeys(top) {
		if !slices.Contains(mailTopKeys, k) {
			return false
		}
	}
	users := nodeChild(top, "users")
	if nodeChild(top, "version") == nil || users == nil || users.Kind != yaml.SequenceNode || len(users.Content) == 0 {
		return false
	}
	for _, u := range users.Content {
		if u.Kind != yaml.MappingNode || nodeChild(u, "password_env") == nil || nodeChild(u, "id") != nil {
			return false
		}
	}
	return true
}

func parseMailFile(p string, doc *yaml.Node) (*mailFile, error) {
	top := doc.Content[0]
	if v, _ := scalarText(nodeChild(top, "version")); v != "1" {
		return nil, errors.New("version isn't 1")
	}
	f := &mailFile{path: p}
	if n := nodeChild(top, "redact"); n != nil {
		if err := checkKeys(n, "redact", []string{"headers"}); err != nil {
			return nil, err
		}
		list, err := oidcTextList(nodeChild(n, "headers"), "redact.headers")
		if err != nil {
			return nil, err
		}
		for _, h := range list {
			f.redact = append(f.redact, strings.ToLower(h))
		}
	}
	n := nodeChild(top, "users")
	if n == nil || n.Kind != yaml.SequenceNode {
		return nil, errors.New("users isn't a list")
	}
	for _, un := range n.Content {
		if err := checkKeys(un, "a user", mailUserKeys); err != nil {
			return nil, err
		}
		name, ok := scalarText(nodeChild(un, "name"))
		if !ok || name == "" {
			return nil, errors.New("a user has no name")
		}
		u := &mailUser{name: name, state: map[string]any{}}
		for _, k := range mailUserKeys[1:] {
			v, err := nodeValue(nodeChild(un, k))
			if err != nil {
				return nil, fmt.Errorf("user %s: %s: %v", name, k, err)
			}
			if v != nil {
				u.state[k] = v
			}
		}
		f.users = append(f.users, u)
	}
	return f, nil
}

func compareMail(b, h *mailFile) ([]Weakening, []ExpectationChange) {
	file := h.path
	if file == "" {
		file = b.path
	}
	var ws []Weakening
	var es []ExpectationChange
	removed := len(h.users) == 0
	heads := map[string]*mailUser{}
	for _, u := range h.users {
		heads[strings.ToLower(u.name)] = u
	}
	for _, bu := range b.users {
		hu, kept := heads[strings.ToLower(bu.name)]
		if !kept {
			if !removed {
				es = append(es, ExpectationChange{Scenario: file, What: "sim_user_removed", From: bu.name, To: answerNone})
			}
			continue
		}
		if changes := jsonPaths("user "+bu.name, unlessEmpty(bu.state), unlessEmpty(hu.state)); len(changes) > 0 {
			ws = append(ws, Weakening{File: file, Kind: "sim_user_changed", Changes: changes,
				Detail: fmt.Sprintf("mail user %s has other folders, seeded messages, addresses, save_sent or password_env, so what the application reads or where its mail lands is checked against another mailbox", bu.name)})
		}
	}
	for _, hu := range h.users {
		found := false
		for _, bu := range b.users {
			if strings.EqualFold(bu.name, hu.name) {
				found = true
			}
		}
		if !found {
			es = append(es, ExpectationChange{Scenario: file, What: "sim_user_added", From: answerNone, To: hu.name})
		}
	}
	if removed {
		return ws, es
	}
	gained, lost := setDelta(b.redact, h.redact)
	var hidden []string
	for _, g := range gained {
		hidden = append(hidden, "redact.headers: + "+strconv.Quote(g))
	}
	if len(lost) > 0 {
		es = append(es, ExpectationChange{Scenario: file, What: "sim_redact_removed", From: "redact.headers " + strings.Join(lost, ", "), To: answerNone})
	}
	if len(hidden) > 0 {
		ws = append(ws, Weakening{File: file, Kind: "sim_redact_widened", Changes: hidden,
			Detail: "the sim now hides more of the mail the application sends, so a claim on a mail fake's received such as none, excludes or differs may pass only because it sees [redacted], and a secret there is no longer found"})
	}
	return ws, es
}
