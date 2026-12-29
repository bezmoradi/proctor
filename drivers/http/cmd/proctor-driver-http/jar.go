package main

import (
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"slices"
	"strings"
	"sync"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/refs"
)

const (
	jarPrefix     = "jar-"
	maxReplayBack = 8
	replayArgKey  = "replay_cookie"
)

type trackedJar struct {
	jar      *cookiejar.Jar
	mu       sync.Mutex
	replaced map[string][]string
}

func (t *trackedJar) Cookies(u *url.URL) []*http.Cookie {
	return t.jar.Cookies(u)
}

func (t *trackedJar) SetCookies(u *url.URL, cookies []*http.Cookie) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, c := range cookies {
		at := *u
		if strings.HasPrefix(c.Path, "/") {
			at.Path = c.Path
		}
		before := valuesOf(t.jar.Cookies(&at), c.Name)
		t.jar.SetCookies(u, []*http.Cookie{c})
		after := valuesOf(t.jar.Cookies(&at), c.Name)
		for _, v := range before {
			if !slices.Contains(after, v) {
				t.remember(c.Name, v)
			}
		}
	}
}

func (t *trackedJar) remember(name, value string) {
	if t.replaced == nil {
		t.replaced = map[string][]string{}
	}
	list := append([]string{value}, t.replaced[name]...)
	if len(list) > maxReplayBack {
		list = list[:maxReplayBack]
	}
	t.replaced[name] = list
}

func valuesOf(cookies []*http.Cookie, name string) []string {
	var out []string
	for _, c := range cookies {
		if c.Name == name {
			out = append(out, c.Value)
		}
	}
	return out
}

func (t *trackedJar) replayHeader(u *url.URL, name string, back int) (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	earlier := t.replaced[name]
	switch {
	case len(earlier) == 0:
		return "", fmt.Errorf("replay_cookie: no response in this jar has replaced or removed cookie %q, so it has no earlier value to send; nothing was sent", name)
	case back > len(earlier):
		if len(earlier) == 1 {
			return "", fmt.Errorf("replay_cookie: the jar keeps 1 earlier value of cookie %q, so back: %d goes further than it; nothing was sent", name, back)
		}
		return "", fmt.Errorf("replay_cookie: the jar keeps %d earlier values of cookie %q, so back: %d goes further than them; nothing was sent", len(earlier), name, back)
	}
	current := t.jar.Cookies(u)
	if len(valuesOf(current, name)) > 1 {
		return "", fmt.Errorf("replay_cookie: the jar holds more than one cookie named %q for %s, with different paths or domains, so which one to replace isn't clear; nothing was sent", name, u.Path)
	}
	value := earlier[back-1]
	var parts []string
	replayed := false
	for _, c := range current {
		v := c.Value
		if c.Name == name {
			v, replayed = value, true
		}
		parts = append(parts, (&http.Cookie{Name: c.Name, Value: v}).String())
	}
	if !replayed {
		parts = append(parts, (&http.Cookie{Name: name, Value: value}).String())
	}
	return strings.Join(parts, "; "), nil
}

type jars struct {
	mu   sync.Mutex
	next int
	open map[string]*trackedJar
}

func (j *jars) add() (string, *trackedJar, error) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return "", nil, err
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.open == nil {
		j.open = map[string]*trackedJar{}
	}
	j.next++
	id := fmt.Sprintf("%s%d", jarPrefix, j.next)
	t := &trackedJar{jar: jar}
	j.open[id] = t
	return id, t, nil
}

func (j *jars) lookup(handle string) (*trackedJar, error) {
	j.mu.Lock()
	jar, ok := j.open[handle]
	j.mu.Unlock()
	if !ok {
		if strings.HasPrefix(handle, jarPrefix) {
			return nil, protocol.Errorf(protocol.CauseInvalidRequest, "the http driver has no open cookie jar %q", handle)
		}
		return nil, protocol.Errorf(protocol.CauseInvalidRequest, "handle %q isn't a cookie jar; %s and %s run on a handle a %s step opened with as", handle, opRequest, opBurst, opRequest)
	}
	return jar, nil
}

func (j *jars) close(handle string) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	if _, ok := j.open[handle]; !ok {
		return false
	}
	delete(j.open, handle)
	return true
}

func (d *driver) clientFor(p protocol.CallParams) (*http.Client, *trackedJar, string, error) {
	switch {
	case p.Open && p.Handle != "":
		return nil, nil, "", protocol.Errorf(protocol.CauseInvalidRequest, "a %s either opens a cookie jar (as) or uses one (on), not both", opRequest)
	case p.Open:
		id, jar, err := d.jars.add()
		if err != nil {
			return nil, nil, "", protocol.Errorf(protocol.CauseDriverFailed, "a cookie jar can't be made: %v", err)
		}
		return d.withJar(jar), nil, id, nil
	case p.Handle != "":
		jar, err := d.jars.lookup(p.Handle)
		if err != nil {
			return nil, nil, "", err
		}
		return d.withJar(jar), jar, "", nil
	}
	return d.client, nil, "", nil
}

func (d *driver) withJar(jar http.CookieJar) *http.Client {
	return &http.Client{Transport: d.client.Transport, CheckRedirect: d.client.CheckRedirect, Jar: jar}
}

func checkReplay(r replayArg) error {
	switch {
	case !validHeaderName(r.Name):
		return fmt.Errorf("replay_cookie: name %q must be a cookie name, written as it is set", r.Name)
	case r.back() < 1 || r.back() > maxReplayBack:
		return fmt.Errorf("replay_cookie: back must be a whole number from 1 to %d, the number of values back from the cookie's newest, not %d", maxReplayBack, r.back())
	}
	return nil
}

func (v *validation) checkReplayArg(args map[string]any) {
	raw, has := args[replayArgKey]
	if !has {
		return
	}
	at := "$.with." + replayArgKey
	if names := refs.NamesIn(raw); len(names) > 0 {
		v.add("EXE-01", at, "%s names the cookie as written, so it can't hold a reference such as ${%s}; write the cookie's name itself", replayArgKey, names[0])
		return
	}
	var r replayArg
	if err := protocol.Decode(raw, &r); err != nil {
		v.add("EXE-01", at, "%s must be { name, back }, with back from 1 to %d: %v", replayArgKey, maxReplayBack, err)
		return
	}
	if !validHeaderName(r.Name) {
		v.add("EXE-01", at, "%s: name %q must be a cookie name, written as it is set", replayArgKey, r.Name)
	}
}
