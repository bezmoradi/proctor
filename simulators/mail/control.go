package simmail

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	ControlPrefix = "/__proctor/"
	RoutesPath    = ControlPrefix + "routes"
	SentPath      = ControlPrefix + "sent"
	IMAPPath      = ControlPrefix + "imap"
	FaultsPath    = ControlPrefix + "faults"
	SeedsPath     = ControlPrefix + "seeds"
	ResetPath     = ControlPrefix + "reset"
	maxControlIn  = 40 << 20
	MinSeedTTL    = time.Second
	MaxSeedTTL    = time.Hour
)

type controlError struct {
	Error string         `json:"error"`
	Code  string         `json:"code,omitempty"`
	Fault map[string]any `json:"fault,omitempty"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func notAllowed(w http.ResponseWriter, allow string) {
	w.Header().Set("Allow", allow)
	writeJSON(w, http.StatusMethodNotAllowed, controlError{Error: "method not allowed; use " + allow, Code: "method_not_allowed"})
}

func forwarded(r *http.Request) bool {
	for _, h := range []string{"Forwarded", "X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "Via"} {
		if r.Header.Get(h) != "" {
			return true
		}
	}
	return false
}

func readBody(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	b, err := io.ReadAll(io.LimitReader(r.Body, maxControlIn+1))
	if err != nil || len(b) > maxControlIn {
		writeJSON(w, http.StatusBadRequest, controlError{Error: fmt.Sprintf("the body must be a JSON object of at most %d bytes", maxControlIn), Code: "bad_request"})
		return nil, false
	}
	return b, true
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	read := r.Method == http.MethodGet || r.Method == http.MethodHead
	p := r.URL.Path
	switch {
	case p == RoutesPath:
		if !read {
			notAllowed(w, "GET, HEAD")
			return
		}
		s.routes(w, forwarded(r))
	case p == SentPath:
		if !read {
			notAllowed(w, "GET, HEAD")
			return
		}
		s.sent(w, r)
	case p == IMAPPath:
		if !read {
			notAllowed(w, "GET, HEAD")
			return
		}
		s.imapLog(w, r)
	case p == FaultsPath:
		switch {
		case read:
			writeJSON(w, http.StatusOK, map[string]any{"faults": s.faults.List(s.now())})
		case r.Method == http.MethodPost:
			s.addFault(w, r)
		default:
			notAllowed(w, "GET, HEAD, POST")
		}
	case strings.HasPrefix(p, FaultsPath+"/") && !strings.Contains(strings.TrimPrefix(p, FaultsPath+"/"), "/"):
		if r.Method != http.MethodDelete {
			notAllowed(w, "DELETE")
			return
		}
		id := strings.TrimPrefix(p, FaultsPath+"/")
		if !s.faults.Remove(id) {
			writeJSON(w, http.StatusNotFound, controlError{Error: fmt.Sprintf("no active fault %q", id), Code: "unknown_fault"})
			return
		}
		s.logf("fault %s deleted", id)
		w.WriteHeader(http.StatusNoContent)
	case p == SeedsPath:
		switch {
		case read:
			writeJSON(w, http.StatusOK, map[string]any{"seeds": s.store.SeedList()})
		case r.Method == http.MethodPost:
			s.addSeed(w, r)
		default:
			notAllowed(w, "GET, HEAD, POST")
		}
	case strings.HasPrefix(p, SeedsPath+"/") && !strings.Contains(strings.TrimPrefix(p, SeedsPath+"/"), "/"):
		if r.Method != http.MethodDelete {
			notAllowed(w, "DELETE")
			return
		}
		id := strings.TrimPrefix(p, SeedsPath+"/")
		n, found := s.store.RemoveSeed(id)
		if !found {
			writeJSON(w, http.StatusNotFound, controlError{Error: fmt.Sprintf("no active seed %q", id), Code: "unknown_seed"})
			return
		}
		s.logf("seed %s deleted with its %d messages", id, n)
		w.WriteHeader(http.StatusNoContent)
	case p == ResetPath:
		if r.Method != http.MethodPost {
			notAllowed(w, "POST")
			return
		}
		s.journal.reset()
		s.faults.Reset()
		if err := s.store.Reset(s.now()); err != nil {
			writeJSON(w, http.StatusInternalServerError, controlError{Error: err.Error(), Code: "internal"})
			return
		}
		s.logf("reset: the log, the faults and the seeds were cleared and the mailboxes hold the configuration's messages again (seq continues after %d)", s.journal.last())
		w.WriteHeader(http.StatusNoContent)
	default:
		writeJSON(w, http.StatusNotFound, controlError{Error: fmt.Sprintf("%s has no control endpoint %s; it has %s, %s, %s, %s, %s and %s", SimName, p, RoutesPath, SentPath, IMAPPath, FaultsPath, SeedsPath, ResetPath), Code: "unknown_endpoint"})
	}
}

func (s *Server) routes(w http.ResponseWriter, fwd bool) {
	users := []map[string]any{}
	for _, u := range s.config.Users {
		folders := []map[string]any{}
		for _, f := range u.Folders {
			folders = append(folders, map[string]any{"name": f.Name, "special_use": f.SpecialUse})
		}
		addrs := u.Addresses
		if addrs == nil {
			addrs = []string{}
		}
		users = append(users, map[string]any{"name": u.Name, "addresses": addrs, "save_sent": u.SaveSent, "folders": folders})
	}
	listeners := map[string]string{}
	for _, l := range s.listeners {
		listeners[l.Kind] = l.Addr
	}
	writeJSON(w, http.StatusOK, map[string]any{"sim": SimName, "version": s.version, "sha256": s.config.SHA256, "hostname": s.hostname, "listeners": listeners, "users": users, "forwarded": fwd})
}

func parseAfter(w http.ResponseWriter, v string) (uint64, bool) {
	if v == "" {
		return 0, true
	}
	n, err := strconv.ParseUint(v, 10, 64)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, controlError{Error: fmt.Sprintf("after %q must be a whole number", v), Code: "bad_request"})
		return 0, false
	}
	return n, true
}

func (s *Server) sent(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var sq SentQuery
	var ok bool
	if sq.After, ok = parseAfter(w, q.Get("after")); !ok {
		return
	}
	sq.To, sq.From = q.Get("to"), q.Get("from")
	if pat := q.Get("subject_matches"); pat != "" {
		re, err := regexp.Compile("^(?:" + pat + ")$")
		if err != nil {
			writeJSON(w, http.StatusBadRequest, controlError{Error: fmt.Sprintf("subject_matches: %v", err), Code: "bad_request"})
			return
		}
		sq.SubjectMatches = re
	}
	a, err := s.journal.Sent(sq)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, controlError{Error: err.Error(), Code: "internal"})
		return
	}
	writeJSON(w, http.StatusOK, a)
}

func (s *Server) imapLog(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var iq IMAPQuery
	var ok bool
	if iq.After, ok = parseAfter(w, q.Get("after")); !ok {
		return
	}
	iq.User, iq.Command = q.Get("user"), strings.ToUpper(q.Get("command"))
	if iq.User != "" && s.config.User(iq.User) == nil {
		writeJSON(w, http.StatusBadRequest, controlError{Error: fmt.Sprintf("user %q is not in the sim's configuration %s", iq.User, s.config.Path), Code: "unknown_user"})
		return
	}
	if iq.Command != "" && !contains(IMAPCommands, iq.Command) {
		writeJSON(w, http.StatusBadRequest, controlError{Error: fmt.Sprintf("command %q is not one of %s", iq.Command, strings.Join(IMAPCommands, ", ")), Code: "bad_request"})
		return
	}
	a, err := s.journal.IMAP(iq)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, controlError{Error: err.Error(), Code: "internal"})
		return
	}
	writeJSON(w, http.StatusOK, a)
}

func (s *Server) addFault(w http.ResponseWriter, r *http.Request) {
	b, ok := readBody(w, r)
	if !ok {
		return
	}
	f, err := ParseFault(b, s.now())
	if err != nil {
		writeJSON(w, http.StatusBadRequest, controlError{Error: err.Error(), Code: "bad_request"})
		return
	}
	if conflict := s.faults.Add(f, s.now()); conflict != nil {
		writeJSON(w, http.StatusConflict, controlError{Error: fmt.Sprintf("%s already has the active fault %s, which expires at %s; a stage or command takes one fault at a time", f.Target(), conflict.ID, conflict.Expires.UTC().Format(time.RFC3339)), Code: "conflict", Fault: conflict.Info()})
		return
	}
	s.logf("fault %s set: %s, until %s", f.ID, f.describe(), f.Expires.UTC().Format(time.RFC3339))
	info := f.Info()
	info["last_seq"] = s.journal.last()
	writeJSON(w, http.StatusCreated, info)
}

type seedRequest struct {
	User     string        `json:"user"`
	Folder   string        `json:"folder"`
	Messages []MessageSpec `json:"messages"`
	TTLMS    int64         `json:"ttl_ms"`
}

func (s *Server) addSeed(w http.ResponseWriter, r *http.Request) {
	b, ok := readBody(w, r)
	if !ok {
		return
	}
	var req seedRequest
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, controlError{Error: fmt.Sprintf("the seed must be a JSON object with user, folder, messages and ttl_ms: %v", err), Code: "bad_request"})
		return
	}
	ttl := time.Duration(req.TTLMS) * time.Millisecond
	switch {
	case ttl < MinSeedTTL || ttl > MaxSeedTTL:
		writeJSON(w, http.StatusBadRequest, controlError{Error: fmt.Sprintf("ttl_ms %d must be from 1000 (1s) to 3600000 (1h)", req.TTLMS), Code: "bad_request"})
		return
	case len(req.Messages) == 0 || len(req.Messages) > MaxSeedsPerCall:
		writeJSON(w, http.StatusBadRequest, controlError{Error: fmt.Sprintf("messages lists %d messages; give 1 to %d", len(req.Messages), MaxSeedsPerCall), Code: "bad_request"})
		return
	}
	if req.Folder == "" {
		req.Folder = "INBOX"
	}
	now := s.now()
	built := make([]*Built, 0, len(req.Messages))
	for i, m := range req.Messages {
		if m.Folder != "" {
			writeJSON(w, http.StatusBadRequest, controlError{Error: fmt.Sprintf("messages[%d]: folder is the seed's, not a message's", i), Code: "bad_request"})
			return
		}
		bm, err := BuildMessage(m, now)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, controlError{Error: fmt.Sprintf("messages[%d]: %v", i, err), Code: "bad_request"})
			return
		}
		built = append(built, bm)
	}
	sd, code, msg := s.store.AddSeed(req.User, req.Folder, built, ttl, now)
	if sd == nil {
		status := http.StatusNotFound
		if code == "too_large" {
			status = http.StatusInsufficientStorage
		}
		writeJSON(w, status, controlError{Error: msg, Code: code})
		return
	}
	s.logf("seed %s put %d messages into %s/%s until %s", sd.ID, len(sd.UIDs), sd.User, sd.Folder, sd.Expires.UTC().Format(time.RFC3339))
	writeJSON(w, http.StatusCreated, map[string]any{"id": sd.ID, "user": sd.User, "folder": sd.Folder, "uids": sd.UIDs, "uidvalidity": sd.Validity, "expires_at": sd.Expires.UTC().Format(time.RFC3339), "last_seq": s.journal.last()})
}
