package mongodb

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/bezmoradi/proctor/protocol"
)

const MaxBytes = 8 << 20

type callArgs struct {
	Connection string         `json:"connection"`
	Collection string         `json:"collection"`
	Filter     map[string]any `json:"filter"`
	Projection map[string]any `json:"projection"`
	Sort       []any          `json:"sort"`
	Limit      any            `json:"limit"`
}

func toBSON(v map[string]any) (bson.D, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var doc bson.D
	if err := bson.UnmarshalExtJSON(b, false, &doc); err != nil {
		return nil, err
	}
	return doc, nil
}

func (d *Driver) Call(ctx context.Context, p protocol.CallParams) (protocol.CallResult, error) {
	start := time.Now()
	if p.Op != OpFind && p.Op != OpCount {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "unknown operation %q", p.Op)
	}
	var a callArgs
	if err := protocol.Decode(p.Args, &a); err != nil {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "%s: %v", p.Op, err)
	}
	c := d.conns[a.Connection]
	if c == nil {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "connection %q is not declared in the policy", a.Connection)
	}
	if !c.declares(a.Collection) {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "collection %q isn't declared for connection %s in the policy; name one of its collections (%s)", a.Collection, c.name, TargetRule)
	}
	m, _ := p.Args.(map[string]any)
	check := &validation{}
	check.document("$.with.filter", a.Filter, 0, true)
	if p.Op == OpFind {
		check.findArgs(m)
	}
	if len(check.r.Problems) > 0 {
		pr := check.r.Problems[0]
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "%s: %s (%s)", pr.Path, pr.Message, pr.Rule)
	}
	filter, err := toBSON(a.Filter)
	if err != nil {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "$.with.filter: filter isn't valid Extended JSON once its values are inserted: %v; insert values that keep it valid (%s)", err, ArgRule)
	}
	client, err := c.open()
	if err != nil {
		return protocol.CallResult{}, err
	}
	qctx, cancel, err := c.deadline(ctx)
	if err != nil {
		return protocol.CallResult{}, err
	}
	defer cancel()
	coll := client.Database(c.database).Collection(a.Collection)
	excerpt := fmt.Sprintf("%s %s %s", p.Op, a.Collection, compact(a.Filter))
	if p.Op == OpCount {
		n, err := coll.CountDocuments(qctx, filter)
		if err != nil {
			return protocol.CallResult{}, c.classify(err, "count")
		}
		return protocol.CallResult{
			Fact: map[string]any{"count": n},
			Evidence: protocol.Evidence{
				Summary:        fmt.Sprintf("count on %s/%s -> %d", a.Connection, a.Collection, n),
				RequestExcerpt: excerpt,
				DurationMS:     time.Since(start).Milliseconds(),
			},
		}, nil
	}
	opts := options.Find()
	if a.Projection != nil {
		pr, err := toBSON(a.Projection)
		if err != nil {
			return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "$.with.projection: projection isn't valid Extended JSON: %v (%s)", err, ArgRule)
		}
		opts.SetProjection(pr)
		excerpt += " projection " + compact(a.Projection)
	}
	if len(a.Sort) > 0 {
		var s bson.D
		for _, e := range a.Sort {
			field, dir, _ := sortKey(e)
			s = append(s, bson.E{Key: field, Value: dir})
		}
		opts.SetSort(s)
		excerpt += " sort " + compact(a.Sort)
	}
	limit := int64(MaxDocuments + 1)
	limited := false
	if raw, ok := m["limit"]; ok {
		n, err := limitOf(raw)
		if err != nil {
			return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "$.with.limit: %v (%s)", err, ArgRule)
		}
		limit, limited = n, true
		excerpt += fmt.Sprintf(" limit %d", n)
	}
	opts.SetLimit(limit)
	cur, err := coll.Find(qctx, filter, opts)
	if err != nil {
		return protocol.CallResult{}, c.classify(err, "find")
	}
	defer func() {
		cctx, ccancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer ccancel()
		_ = cur.Close(cctx)
	}()
	docs := []any{}
	size := 0
	for cur.Next(qctx) {
		if !limited && len(docs) == MaxDocuments {
			return protocol.CallResult{}, protocol.Errorf(protocol.CauseUnsupportedResult, "more than %d documents match; give limit (1 to %d), or narrow the filter", MaxDocuments, MaxDocuments)
		}
		b, err := bson.MarshalExtJSON(cur.Current, false, false)
		if err != nil {
			return protocol.CallResult{}, protocol.Errorf(protocol.CauseUnsupportedResult, "document %d can't be written as Extended JSON: %v", len(docs), err)
		}
		size += len(b)
		if size > MaxBytes {
			return protocol.CallResult{}, protocol.Errorf(protocol.CauseUnsupportedResult, "the documents come to more than %d MiB; read fewer fields with projection, or fewer documents with limit or the filter", MaxBytes>>20)
		}
		dec := json.NewDecoder(bytes.NewReader(b))
		dec.UseNumber()
		var doc map[string]any
		if err := dec.Decode(&doc); err != nil {
			return protocol.CallResult{}, protocol.Errorf(protocol.CauseUnsupportedResult, "document %d: %v", len(docs), err)
		}
		docs = append(docs, doc)
	}
	if err := cur.Err(); err != nil {
		return protocol.CallResult{}, c.classify(err, "find")
	}
	noun := "documents"
	if len(docs) == 1 {
		noun = "document"
	}
	return protocol.CallResult{
		Fact: map[string]any{"count": len(docs), "documents": docs},
		Evidence: protocol.Evidence{
			Summary:        fmt.Sprintf("find on %s/%s -> %d %s", a.Connection, a.Collection, len(docs), noun),
			RequestExcerpt: excerpt,
			DurationMS:     time.Since(start).Milliseconds(),
		},
	}, nil
}

func compact(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return strings.TrimSpace(string(b))
}
