package simhttp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"time"

	"proctor/simulators/simyaml"
)

const MaxAnswers = 100

type AnswerSpec struct {
	Status    int               `json:"status,omitempty"`
	Headers   map[string]string `json:"headers,omitempty"`
	JSON      json.RawMessage   `json:"json,omitempty"`
	Text      *string           `json:"text,omitempty"`
	Anthropic json.RawMessage   `json:"anthropic,omitempty"`
	OpenAI    json.RawMessage   `json:"openai,omitempty"`
	Responses json.RawMessage   `json:"openai_responses,omitempty"`
	Error     *string           `json:"error,omitempty"`
	DelayMS   int64             `json:"delay_ms,omitempty"`
}

func decodeValue(raw json.RawMessage) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("trailing data")
	}
	return v, nil
}

func (rt *Route) answerRoutes(specs []AnswerSpec) ([]*Route, error) {
	out := make([]*Route, 0, len(specs))
	for i, a := range specs {
		r, err := rt.answerRoute(a)
		if err != nil {
			msg := err.Error()
			if le, ok := errors.AsType[*simyaml.LoadError](err); ok {
				msg = le.Msg
			}
			msg = strings.TrimPrefix(msg, "route "+rt.ID+": ")
			return nil, fmt.Errorf("answers[%d]: %s", i, msg)
		}
		out = append(out, r)
	}
	return out, nil
}

func (rt *Route) answerRoute(a AnswerSpec) (*Route, error) {
	r := &Route{ID: rt.ID, Method: rt.Method, Path: rt.Path, params: rt.params, status: 200}
	if a.Status != 0 {
		if a.Status < 200 || a.Status > 599 {
			return nil, errors.New("status must be from 200 to 599")
		}
		r.status = a.Status
	}
	bodies := 0
	for _, set := range []bool{a.JSON != nil, a.Text != nil, a.Anthropic != nil, a.OpenAI != nil, a.Responses != nil, a.Error != nil} {
		if set {
			bodies++
		}
	}
	ai := a.Anthropic != nil || a.OpenAI != nil || a.Responses != nil
	switch {
	case bodies > 1:
		return nil, errors.New("give at most one of " + answerBodiesText("and"))
	case bodies == 1 && (r.status == 204 || r.status == 304):
		return nil, fmt.Errorf("a %d answer has no body", r.status)
	case ai && r.status != 200:
		return nil, errors.New(errAIStatus)
	case a.Error != nil && a.Status != 0:
		return nil, errors.New(errErrorStatus)
	}
	if a.DelayMS != 0 {
		if a.DelayMS < MinDelay.Milliseconds() || a.DelayMS > MaxDelay.Milliseconds() {
			return nil, fmt.Errorf("delay_ms must be from 1 to %d", MaxDelay.Milliseconds())
		}
		r.delay = time.Duration(a.DelayMS) * time.Millisecond
	}
	for _, name := range slices.Sorted(maps.Keys(a.Headers)) {
		v := a.Headers[name]
		lower := strings.ToLower(name)
		switch {
		case !headerNameRE.MatchString(name):
			return nil, fmt.Errorf("headers: %q is not a header name", name)
		case forbiddenResponseHeaders[lower]:
			return nil, fmt.Errorf("headers can't set %s; the sim sets it", name)
		case strings.ContainsAny(v, "\r\n"):
			return nil, fmt.Errorf("headers.%s holds a line break", name)
		case lower == "content-type" && (ai || a.Error != nil):
			return nil, errors.New("headers can't set Content-Type for " + errOwnContentType)
		}
		if err := r.checkTemplates(v, nil); err != nil {
			return nil, err
		}
		r.header = append(r.header, [2]string{name, v})
	}
	switch {
	case a.JSON != nil:
		v, err := decodeValue(a.JSON)
		if err != nil {
			return nil, fmt.Errorf("json is not valid JSON: %v", err)
		}
		if err := r.checkValueTemplates(v, nil); err != nil {
			return nil, err
		}
		r.json, r.hasJSON = v, true
	case a.Error != nil:
		if err := r.useProviderError(*a.Error, rt); err != nil {
			return nil, fmt.Errorf("error: %v", err)
		}
	case a.Text != nil:
		if err := r.checkTemplates(*a.Text, nil); err != nil {
			return nil, err
		}
		r.text, r.hasText = *a.Text, true
	case ai:
		kind, raw := KindAnthropic, a.Anthropic
		switch {
		case a.OpenAI != nil:
			kind, raw = KindOpenAI, a.OpenAI
		case a.Responses != nil:
			kind, raw = KindResponses, a.Responses
		}
		v, err := decodeValue(raw)
		if err != nil {
			return nil, fmt.Errorf("%s is not valid JSON: %v", kind, err)
		}
		answer, err := buildAIAnswer(kind, v, kind)
		if err != nil {
			return nil, err
		}
		if rt.validate != "" && rt.validate != kind {
			return nil, fmt.Errorf("the route validates %s requests, and this answer is %s", rt.validate, kind)
		}
		for _, t := range answer.templated() {
			if err := r.checkValueTemplates(t, nil); err != nil {
				return nil, err
			}
		}
		r.ai = answer
	}
	return r, nil
}
