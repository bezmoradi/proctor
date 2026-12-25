package simexpiry

import (
	"fmt"
	"net/http"
	"time"
)

type Log map[string]time.Time

func (l *Log) Note(id string, at time.Time) {
	if *l == nil {
		*l = Log{}
	}
	(*l)[id] = at
}

func (l Log) Missing(noun, id string) (status int, message, code string) {
	if at, ok := l[id]; ok {
		return http.StatusGone, fmt.Sprintf("%s %q expired at %s", noun, id, at.UTC().Format(time.RFC3339)), "expired_" + noun
	}
	return http.StatusNotFound, fmt.Sprintf("no active %s %q", noun, id), "unknown_" + noun
}
