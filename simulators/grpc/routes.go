package simgrpc

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/bufbuild/protocompile"
	"github.com/bufbuild/protocompile/linker"
	"github.com/bufbuild/protocompile/reporter"
	"go.yaml.in/yaml/v3"
	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/dynamicpb"
	"google.golang.org/protobuf/types/known/anypb"

	"github.com/bezmoradi/proctor/protocol/duration"
	"proctor/simulators/simyaml"
)

const (
	MaxRouteFile  = 8 << 20
	MaxProtoFile  = 8 << 20
	MaxProtos     = 100
	MaxRoutes     = 1000
	MaxReplies    = 1000
	MaxDetails    = 20
	MinDelay      = time.Millisecond
	MaxDelay      = 10 * time.Minute
	HealthService = "grpc.health.v1.Health"
	SimService    = "proctor.sim.v1.Sim"
	IdentityName  = SimService + "/Routes"
)

var (
	idRE       = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)
	metaNameRE = regexp.MustCompile(`^[0-9a-z_.-]+$`)
	protoErrAt = regexp.MustCompile(`\(line \d+:\d+\): `)
)

var builtinRedacted = []string{"authorization", "proxy-authorization", "cookie", "set-cookie", "x-auth-token", "x-subject-token", "private-token", "x-api-key"}

var CodeNames = map[string]codes.Code{
	"CANCELLED":           codes.Canceled,
	"UNKNOWN":             codes.Unknown,
	"INVALID_ARGUMENT":    codes.InvalidArgument,
	"DEADLINE_EXCEEDED":   codes.DeadlineExceeded,
	"NOT_FOUND":           codes.NotFound,
	"ALREADY_EXISTS":      codes.AlreadyExists,
	"PERMISSION_DENIED":   codes.PermissionDenied,
	"RESOURCE_EXHAUSTED":  codes.ResourceExhausted,
	"FAILED_PRECONDITION": codes.FailedPrecondition,
	"ABORTED":             codes.Aborted,
	"OUT_OF_RANGE":        codes.OutOfRange,
	"UNIMPLEMENTED":       codes.Unimplemented,
	"INTERNAL":            codes.Internal,
	"UNAVAILABLE":         codes.Unavailable,
	"DATA_LOSS":           codes.DataLoss,
	"UNAUTHENTICATED":     codes.Unauthenticated,
}

func CodeName(c codes.Code) string {
	if c == codes.OK {
		return "OK"
	}
	for name, v := range CodeNames {
		if v == c {
			return name
		}
	}
	return "CODE_" + strconv.Itoa(int(c))
}

func codeList() string {
	names := simyaml.SortedKeys(CodeNames)
	return strings.Join(names, ", ")
}

type fileSpec struct {
	Version int         `yaml:"version"`
	Protos  []string    `yaml:"protos"`
	Redact  redactSpec  `yaml:"redact"`
	Routes  []routeSpec `yaml:"routes"`
}

type redactSpec struct {
	Metadata []string `yaml:"metadata"`
	Fields   []string `yaml:"fields"`
}

type routeSpec struct {
	ID      string      `yaml:"id"`
	Match   matchSpec   `yaml:"match"`
	Respond respondSpec `yaml:"respond"`
}

type matchSpec struct {
	Service  string    `yaml:"service"`
	Method   string    `yaml:"method"`
	Message  yaml.Node `yaml:"message"`
	Metadata yaml.Node `yaml:"metadata"`
}

type respondSpec struct {
	Message  yaml.Node   `yaml:"message"`
	Messages yaml.Node   `yaml:"messages"`
	Status   *statusSpec `yaml:"status"`
	Delay    string      `yaml:"delay"`
}

type statusSpec struct {
	Code    string    `yaml:"code"`
	Message string    `yaml:"message"`
	Details yaml.Node `yaml:"details"`
}

type valueMatch struct {
	name  string
	exact string
	re    *regexp.Regexp
	src   string
}

type Answer struct {
	Code    codes.Code
	Message string
	Details []*anypb.Any
}

type Route struct {
	ID         string
	Service    string
	Method     string
	Full       string
	desc       protoreflect.MethodDescriptor
	metadata   []valueMatch
	message    any
	hasMessage bool
	reply      proto.Message
	replies    []proto.Message
	stream     bool
	status     *Answer
	delay      time.Duration
}

type Routes struct {
	Path         string
	SHA256       string
	Files        map[string]string
	List         []*Route
	Methods      map[string]protoreflect.MethodDescriptor
	Services     []string
	types        *typeResolver
	byID         map[string]*Route
	redactMeta   map[string]bool
	redactFields [][]string
}

func (rs *Routes) Has(id string) bool {
	_, ok := rs.byID[id]
	return ok
}

func (rs *Routes) MethodNames() []string {
	return simyaml.SortedKeys(rs.Methods)
}

func Load(path string) (*Routes, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("%s is a symbolic link; name the route file itself", path)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	if info.Size() > MaxRouteFile {
		return nil, fmt.Errorf("%s is larger than %d bytes", path, MaxRouteFile)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(data)
	doc, err := simyaml.ParseStrict(data)
	if err != nil {
		return nil, err
	}
	var spec fileSpec
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&spec); err != nil {
		return nil, &simyaml.LoadError{Msg: simyaml.Explain(err, reflect.TypeOf(&spec))}
	}
	rs := &Routes{Path: path, SHA256: hex.EncodeToString(sum[:]), Files: map[string]string{}, byID: map[string]*Route{}, Methods: map[string]protoreflect.MethodDescriptor{}}
	if err := rs.build(&spec, doc, filepath.Dir(path)); err != nil {
		return nil, err
	}
	return rs, nil
}

func (rs *Routes) build(spec *fileSpec, doc *yaml.Node, dir string) error {
	top := doc.Content[0]
	if top.Kind != yaml.MappingNode {
		return simyaml.NodeErrAt(top, "the route file must be a mapping with version, protos and routes")
	}
	if spec.Version != 1 {
		return simyaml.NodeErrAt(simyaml.Child(top, "version"), "version must be 1")
	}
	if err := rs.compile(spec.Protos, simyaml.OrNode(simyaml.Child(top, "protos"), top), dir); err != nil {
		return err
	}
	if err := rs.buildRedact(spec.Redact, simyaml.Child(top, "redact")); err != nil {
		return err
	}
	routesNode := simyaml.Child(top, "routes")
	if len(spec.Routes) == 0 {
		return simyaml.NodeErrAt(simyaml.OrNode(routesNode, top), "routes must list at least one route")
	}
	if len(spec.Routes) > MaxRoutes {
		return simyaml.NodeErrAt(routesNode, "routes lists %d routes; at most %d", len(spec.Routes), MaxRoutes)
	}
	seen := map[string]int{}
	firstID := map[string]string{}
	for i := range spec.Routes {
		n := simyaml.Item(routesNode, i)
		r, key, err := rs.buildRoute(&spec.Routes[i], n)
		if err != nil {
			return err
		}
		if line, dup := seen[r.ID]; dup {
			return simyaml.NodeErrAt(simyaml.OrNode(simyaml.Child(n, "id"), n), "duplicate route id %q (first at line %d)", r.ID, line)
		}
		seen[r.ID] = n.Line
		if other, dup := firstID[key]; dup {
			return simyaml.NodeErrAt(simyaml.OrNode(simyaml.Child(n, "match"), n), "route %s has the same match as route %s, which comes first and always wins; change one of them or remove one", r.ID, other)
		}
		firstID[key] = r.ID
		rs.List = append(rs.List, r)
		rs.byID[r.ID] = r
	}
	return nil
}

func (rs *Routes) compile(names []string, n *yaml.Node, dir string) error {
	if len(names) == 0 {
		return simyaml.NodeErrAt(n, "protos must list the .proto files that define the services the routes answer, relative to the route file's folder, imports included")
	}
	if len(names) > MaxProtos {
		return simyaml.NodeErrAt(n, "protos lists %d files; at most %d", len(names), MaxProtos)
	}
	sources := map[string][]byte{}
	for i, name := range names {
		at := simyaml.OrNode(simyaml.Item(n, i), n)
		if !strings.HasSuffix(name, ".proto") {
			return simyaml.NodeErrAt(at, "protos: %q must name a .proto file", name)
		}
		if _, dup := sources[name]; dup {
			return simyaml.NodeErrAt(at, "protos lists %s twice", name)
		}
		if isStandardImport(name) {
			return simyaml.NodeErrAt(at, "protos: %s is a standard import the sim already has; leave it out", name)
		}
		b, err := readRelFile(dir, name, MaxProtoFile)
		if err != nil {
			return simyaml.NodeErrAt(at, "protos: %s: %v", name, err)
		}
		sources[name] = b
		s := sha256.Sum256(b)
		rs.Files[name] = hex.EncodeToString(s[:])
	}
	var problems []string
	rep := reporter.NewReporter(func(err reporter.ErrorWithPos) error {
		problems = append(problems, err.Error())
		return nil
	}, nil)
	compiler := protocompile.Compiler{
		Resolver: protocompile.WithStandardImports(&protocompile.SourceResolver{Accessor: func(p string) (io.ReadCloser, error) {
			if b, ok := sources[p]; ok {
				return io.NopCloser(bytes.NewReader(b)), nil
			}
			if isStandardImport(p) {
				return nil, os.ErrNotExist
			}
			return nil, fmt.Errorf("%s isn't listed in protos; list every .proto file the sim compiles, imports included, relative to the route file's folder, so Proctor hashes each one", p)
		}}),
		Reporter:       rep,
		SourceInfoMode: protocompile.SourceInfoNone,
	}
	files, err := compiler.Compile(context.Background(), names...)
	if len(problems) > 0 {
		if len(problems) > 5 {
			problems = append(problems[:5], fmt.Sprintf("and %d more", len(problems)-5))
		}
		return simyaml.NodeErrAt(n, "protos don't compile: %s", strings.Join(problems, "; "))
	}
	if err != nil {
		return simyaml.NodeErrAt(n, "protos don't compile: %v", err)
	}
	rs.types = &typeResolver{files: files}
	services := map[string]bool{}
	for _, f := range files {
		svcs := f.Services()
		for i := 0; i < svcs.Len(); i++ {
			sd := svcs.Get(i)
			services[string(sd.FullName())] = true
			ms := sd.Methods()
			for j := 0; j < ms.Len(); j++ {
				md := ms.Get(j)
				rs.Methods[string(sd.FullName())+"/"+string(md.Name())] = md
			}
		}
	}
	rs.Services = simyaml.SortedKeys(services)
	if len(rs.Services) == 0 {
		return simyaml.NodeErrAt(n, "protos define no service, so no route can answer; list the .proto file that defines the service the application calls")
	}
	return nil
}

func isStandardImport(name string) bool {
	return strings.HasPrefix(name, "google/protobuf/")
}

type typeResolver struct {
	files linker.Files
}

func (t *typeResolver) FindMessageByName(name protoreflect.FullName) (protoreflect.MessageType, error) {
	if mt, err := t.files.AsResolver().FindMessageByName(name); err == nil {
		return mt, nil
	}
	return protoregistry.GlobalTypes.FindMessageByName(name)
}

func (t *typeResolver) FindMessageByURL(url string) (protoreflect.MessageType, error) {
	if mt, err := t.files.AsResolver().FindMessageByURL(url); err == nil {
		return mt, nil
	}
	return protoregistry.GlobalTypes.FindMessageByURL(url)
}

func (t *typeResolver) FindExtensionByName(field protoreflect.FullName) (protoreflect.ExtensionType, error) {
	if xt, err := t.files.AsResolver().FindExtensionByName(field); err == nil {
		return xt, nil
	}
	return protoregistry.GlobalTypes.FindExtensionByName(field)
}

func (t *typeResolver) FindExtensionByNumber(message protoreflect.FullName, field protoreflect.FieldNumber) (protoreflect.ExtensionType, error) {
	if xt, err := t.files.AsResolver().FindExtensionByNumber(message, field); err == nil {
		return xt, nil
	}
	return protoregistry.GlobalTypes.FindExtensionByNumber(message, field)
}

func (rs *Routes) buildRedact(r redactSpec, n *yaml.Node) error {
	rs.redactMeta = map[string]bool{}
	for _, h := range builtinRedacted {
		rs.redactMeta[h] = true
	}
	for i, h := range r.Metadata {
		lower := strings.ToLower(h)
		if !metaNameRE.MatchString(lower) {
			return simyaml.NodeErrAt(simyaml.OrNode(simyaml.Item(simyaml.Child(n, "metadata"), i), n), "redact.metadata: %q is not a metadata key", h)
		}
		rs.redactMeta[lower] = true
	}
	for i, p := range r.Fields {
		parts := strings.Split(p, ".")
		if slices.Contains(parts, "") {
			return simyaml.NodeErrAt(simyaml.OrNode(simyaml.Item(simyaml.Child(n, "fields"), i), n), "redact.fields: %q must be field names joined by dots, such as card.number", p)
		}
		rs.redactFields = append(rs.redactFields, parts)
	}
	return nil
}

func (rs *Routes) buildRoute(s *routeSpec, n *yaml.Node) (*Route, string, error) {
	r := &Route{ID: s.ID}
	if !idRE.MatchString(s.ID) {
		return nil, "", simyaml.NodeErrAt(simyaml.OrNode(simyaml.Child(n, "id"), n), "route id %q must match ^[a-z][a-z0-9_]{0,62}$", s.ID)
	}
	m := simyaml.Child(n, "match")
	if m == nil {
		return nil, "", simyaml.NodeErrAt(n, "route %s has no match", s.ID)
	}
	svcNode, methodNode := simyaml.OrNode(simyaml.Child(m, "service"), m), simyaml.OrNode(simyaml.Child(m, "method"), m)
	switch {
	case s.Match.Service == "":
		return nil, "", simyaml.NodeErrAt(svcNode, "route %s: service is required, the service's full name such as payments.v1.Payments; the protos define %s", s.ID, strings.Join(rs.Services, ", "))
	case s.Match.Service == HealthService || s.Match.Service == SimService:
		return nil, "", simyaml.NodeErrAt(svcNode, "route %s: the sim answers %s itself", s.ID, s.Match.Service)
	case !slices.Contains(rs.Services, s.Match.Service):
		return nil, "", simyaml.NodeErrAt(svcNode, "route %s: service %s isn't defined in protos, which define %s", s.ID, s.Match.Service, strings.Join(rs.Services, ", "))
	case s.Match.Method == "":
		return nil, "", simyaml.NodeErrAt(methodNode, "route %s: method is required, the method's name such as Charge", s.ID)
	}
	r.Service, r.Method = s.Match.Service, s.Match.Method
	r.Full = r.Service + "/" + r.Method
	md, ok := rs.Methods[r.Full]
	if !ok {
		return nil, "", simyaml.NodeErrAt(methodNode, "route %s: service %s has no method %s; it has %s", s.ID, r.Service, r.Method, strings.Join(rs.methodsOf(r.Service), ", "))
	}
	if md.IsStreamingClient() {
		kind := "client-streaming"
		if md.IsStreamingServer() {
			kind = "bidirectional streaming"
		}
		return nil, "", simyaml.NodeErrAt(methodNode, "route %s: %s is a %s method; the sim answers unary and server-streaming methods only", s.ID, r.Full, kind)
	}
	r.desc, r.stream = md, md.IsStreamingServer()
	var err error
	if r.metadata, err = metadataMatches(&s.Match.Metadata, s.ID); err != nil {
		return nil, "", err
	}
	if s.Match.Message.Kind != 0 {
		if err := literalMessage(&s.Match.Message, s.ID, "match.message"); err != nil {
			return nil, "", err
		}
		v, err := nodeJSON(&s.Match.Message)
		if err != nil {
			return nil, "", err
		}
		c, err := rs.canonicalSubset(md.Input(), v)
		if err != nil {
			return nil, "", simyaml.NodeErrAt(&s.Match.Message, "route %s: match.message for %s: %v", s.ID, md.Input().FullName(), err)
		}
		r.message, r.hasMessage = c, true
	}
	key, err := r.matchKey()
	if err != nil {
		return nil, "", simyaml.NodeErrAt(m, "route %s: %v", s.ID, err)
	}
	if err := rs.buildRespond(r, &s.Respond, simyaml.Child(n, "respond"), n); err != nil {
		return nil, "", err
	}
	return r, key, nil
}

func (rs *Routes) methodsOf(service string) []string {
	var out []string
	for _, full := range simyaml.SortedKeys(rs.Methods) {
		if svc, method, _ := strings.Cut(full, "/"); svc == service {
			out = append(out, method)
		}
	}
	return out
}

func metadataMatches(n *yaml.Node, id string) ([]valueMatch, error) {
	if n.Kind == 0 {
		return nil, nil
	}
	if n.Kind != yaml.MappingNode {
		return nil, simyaml.NodeErrAt(n, "route %s: match.metadata must be a mapping of keys to values", id)
	}
	var out []valueMatch
	seen := map[string]bool{}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		name := strings.ToLower(k.Value)
		switch {
		case !metaNameRE.MatchString(name):
			return nil, simyaml.NodeErrAt(k, "route %s: match.metadata: %q is not a metadata key", id, k.Value)
		case strings.HasPrefix(name, "grpc-"):
			return nil, simyaml.NodeErrAt(k, "route %s: match.metadata: %s is a key gRPC itself sets", id, k.Value)
		case seen[name]:
			return nil, simyaml.NodeErrAt(k, "route %s: match.metadata names %s twice (keys ignore case)", id, name)
		}
		seen[name] = true
		vm := valueMatch{name: name}
		switch v.Kind {
		case yaml.ScalarNode:
			if v.ShortTag() == "!!null" {
				return nil, simyaml.NodeErrAt(v, "route %s: match.metadata.%s: give the exact text or { matches: <RE2> }", id, k.Value)
			}
			vm.exact = v.Value
		case yaml.MappingNode:
			if len(v.Content) != 2 || v.Content[0].Value != "matches" || v.Content[1].Kind != yaml.ScalarNode {
				return nil, simyaml.NodeErrAt(v, "route %s: match.metadata.%s: a mapping takes only matches: <RE2 pattern>", id, k.Value)
			}
			src := v.Content[1].Value
			re, err := regexp.Compile(`^(?:` + src + `)$`)
			if err != nil {
				return nil, simyaml.NodeErrAt(v.Content[1], "route %s: match.metadata.%s: invalid RE2 pattern: %v", id, k.Value, err)
			}
			vm.re, vm.src = re, src
		default:
			return nil, simyaml.NodeErrAt(v, "route %s: match.metadata.%s: give the exact text or { matches: <RE2> }", id, k.Value)
		}
		out = append(out, vm)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out, nil
}

func (r *Route) matchKey() (string, error) {
	meta := make([]any, len(r.metadata))
	for i, v := range r.metadata {
		if v.re != nil {
			meta[i] = []string{v.name, "re", v.src}
		} else {
			meta[i] = []string{v.name, "exact", v.exact}
		}
	}
	b, err := json.Marshal([]any{r.Full, meta, r.hasMessage, r.message})
	return string(b), err
}

func (rs *Routes) buildRespond(r *Route, s *respondSpec, n, routeNode *yaml.Node) error {
	at := simyaml.OrNode(n, routeNode)
	hasMessage, hasMessages, hasStatus := s.Message.Kind != 0, s.Messages.Kind != 0, s.Status != nil
	switch {
	case r.stream && hasMessage:
		return simyaml.NodeErrAt(simyaml.OrNode(simyaml.Child(n, "message"), at), "route %s: %s is a server-streaming method, so it answers with messages, a list, optionally followed by a status", r.ID, r.Full)
	case !r.stream && hasMessages:
		return simyaml.NodeErrAt(simyaml.OrNode(simyaml.Child(n, "messages"), at), "route %s: %s is a unary method, so it answers with one message or a status; messages is for a server-streaming method", r.ID, r.Full)
	case !r.stream && hasMessage == hasStatus:
		return simyaml.NodeErrAt(at, "route %s: respond takes exactly one of message and status", r.ID)
	case r.stream && !hasMessages && !hasStatus:
		return simyaml.NodeErrAt(at, "route %s: respond takes messages, a status, or messages followed by a status", r.ID)
	}
	out := r.desc.Output()
	if hasMessage {
		msg, err := rs.answerMessage(out, &s.Message)
		if err != nil {
			return simyaml.NodeErrAt(&s.Message, "route %s: respond.message for %s: %v", r.ID, out.FullName(), err)
		}
		r.reply = msg
	}
	if hasMessages {
		if s.Messages.Kind != yaml.SequenceNode {
			return simyaml.NodeErrAt(&s.Messages, "route %s: respond.messages must be a list of messages", r.ID)
		}
		if len(s.Messages.Content) > MaxReplies {
			return simyaml.NodeErrAt(&s.Messages, "route %s: respond.messages lists %d messages; at most %d", r.ID, len(s.Messages.Content), MaxReplies)
		}
		for i, mn := range s.Messages.Content {
			msg, err := rs.answerMessage(out, mn)
			if err != nil {
				return simyaml.NodeErrAt(mn, "route %s: respond.messages[%d] for %s: %v", r.ID, i, out.FullName(), err)
			}
			r.replies = append(r.replies, msg)
		}
	}
	if hasStatus {
		a, err := rs.buildStatus(s.Status, simyaml.OrNode(simyaml.Child(n, "status"), at), r.ID)
		if err != nil {
			return err
		}
		r.status = a
	}
	if s.Delay != "" {
		d, err := duration.Parse(s.Delay)
		if err != nil || d < MinDelay || d > MaxDelay {
			return simyaml.NodeErrAt(simyaml.OrNode(simyaml.Child(n, "delay"), at), "route %s: delay %q must be a duration from 1ms to 10m, such as 200ms", r.ID, s.Delay)
		}
		r.delay = d
	}
	return nil
}

func (rs *Routes) buildStatus(s *statusSpec, n *yaml.Node, id string) (*Answer, error) {
	codeNode := simyaml.OrNode(simyaml.Child(n, "code"), n)
	if s.Code == "OK" {
		return nil, simyaml.NodeErrAt(codeNode, "route %s: status.code OK is a success; answer with message (or messages) instead", id)
	}
	code, ok := CodeNames[s.Code]
	if !ok {
		return nil, simyaml.NodeErrAt(codeNode, "route %s: status.code %q must be one of %s", id, s.Code, codeList())
	}
	a := &Answer{Code: code, Message: s.Message}
	if s.Details.Kind == 0 {
		return a, nil
	}
	if s.Details.Kind != yaml.SequenceNode {
		return nil, simyaml.NodeErrAt(&s.Details, "route %s: status.details must be a list of messages, each with \"@type\", such as { \"@type\": google.rpc.ErrorInfo, reason: CARD_DECLINED }", id)
	}
	if len(s.Details.Content) > MaxDetails {
		return nil, simyaml.NodeErrAt(&s.Details, "route %s: status.details lists %d details; at most %d", id, len(s.Details.Content), MaxDetails)
	}
	for i, dn := range s.Details.Content {
		det, err := rs.detail(dn)
		if err != nil {
			return nil, simyaml.NodeErrAt(dn, "route %s: status.details[%d]: %v", id, i, err)
		}
		a.Details = append(a.Details, det)
	}
	return a, nil
}

func (rs *Routes) detail(n *yaml.Node) (*anypb.Any, error) {
	if err := literalMessage(n, "", ""); err != nil {
		return nil, err
	}
	v, err := nodeJSON(n)
	if err != nil {
		return nil, err
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New("a detail is a mapping with \"@type\" and the message's fields")
	}
	t, ok := m["@type"].(string)
	if !ok || t == "" {
		return nil, errors.New("a detail needs \"@type\", the message's full name such as google.rpc.ErrorInfo")
	}
	if !strings.Contains(t, "/") {
		m["@type"] = "type.googleapis.com/" + t
	}
	b, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	out := &anypb.Any{}
	if err := (protojson.UnmarshalOptions{Resolver: rs.types}).Unmarshal(b, out); err != nil {
		return nil, cleanProtoErr(err)
	}
	return out, nil
}

func (rs *Routes) answerMessage(md protoreflect.MessageDescriptor, n *yaml.Node) (proto.Message, error) {
	if err := literalMessage(n, "", ""); err != nil {
		return nil, err
	}
	v, err := nodeJSON(n)
	if err != nil {
		return nil, err
	}
	if _, ok := v.(map[string]any); !ok {
		return nil, errors.New("a message is a mapping of its fields")
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	msg := dynamicpb.NewMessage(md)
	if err := (protojson.UnmarshalOptions{Resolver: rs.types}).Unmarshal(b, msg); err != nil {
		return nil, cleanProtoErr(err)
	}
	return msg, nil
}

func cleanProtoErr(err error) error {
	msg := strings.ReplaceAll(err.Error(), "\u00a0", " ")
	msg = strings.TrimPrefix(msg, "proto: ")
	msg = protoErrAt.ReplaceAllString(msg, "")
	return errors.New(msg)
}

func readRelFile(dir, name string, limit int64) ([]byte, error) {
	if filepath.IsAbs(name) || strings.HasPrefix(name, "/") || strings.Contains(name, `\`) {
		return nil, errors.New("the path must be relative to the route file's folder")
	}
	parts := strings.Split(name, "/")
	for _, p := range parts {
		if p == ".." {
			return nil, errors.New("the path can't hold ..")
		}
		if p == "" || p == "." {
			return nil, errors.New("the path must be in clean form, without empty or . segments")
		}
	}
	at := dir
	for i, p := range parts {
		at = filepath.Join(at, p)
		info, err := os.Lstat(at)
		if err != nil {
			return nil, err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("%s is a symbolic link", filepath.Join(parts[:i+1]...))
		}
		if i == len(parts)-1 {
			if !info.Mode().IsRegular() {
				return nil, errors.New("not a regular file")
			}
			if info.Size() > limit {
				return nil, fmt.Errorf("larger than %d bytes", limit)
			}
		}
	}
	b, err := os.ReadFile(at)
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("larger than %d bytes", limit)
	}
	return b, nil
}

func literalMessage(n *yaml.Node, id, at string) error {
	switch n.Kind {
	case yaml.MappingNode:
		if len(n.Content) == 2 && n.Content[0].Value == "matches" && n.Content[1].Kind == yaml.ScalarNode {
			if id == "" {
				return errors.New("{ matches: ... } isn't supported in a message")
			}
			return simyaml.NodeErrAt(n, "route %s: %s: { matches: ... } isn't supported in message, which is matched as exact values, so it would only match a message whose one field is matches; leave the field out of match and check it with a matcher on the fake driver's received", id, at)
		}
		for i := 0; i+1 < len(n.Content); i += 2 {
			if err := literalMessage(n.Content[i+1], id, at+"."+n.Content[i].Value); err != nil {
				return err
			}
		}
	case yaml.SequenceNode:
		for i, c := range n.Content {
			if err := literalMessage(c, id, fmt.Sprintf("%s[%d]", at, i)); err != nil {
				return err
			}
		}
	}
	return nil
}

func nodeJSON(n *yaml.Node) (any, error) {
	switch n.Kind {
	case yaml.ScalarNode:
		switch n.ShortTag() {
		case "!!null":
			return nil, nil
		case "!!bool":
			var b bool
			if err := n.Decode(&b); err != nil {
				return nil, simyaml.NodeErrAt(n, "%v", err)
			}
			return b, nil
		case "!!int":
			var i int64
			if err := n.Decode(&i); err == nil {
				return json.Number(strconv.FormatInt(i, 10)), nil
			}
			var u uint64
			if err := n.Decode(&u); err == nil {
				return json.Number(strconv.FormatUint(u, 10)), nil
			}
			var f float64
			if err := n.Decode(&f); err != nil {
				return nil, simyaml.NodeErrAt(n, "%v", err)
			}
			return json.Number(strconv.FormatFloat(f, 'g', -1, 64)), nil
		case "!!float":
			var f float64
			if err := n.Decode(&f); err != nil {
				return nil, simyaml.NodeErrAt(n, "%v", err)
			}
			if math.IsNaN(f) || math.IsInf(f, 0) {
				return nil, simyaml.NodeErrAt(n, "%s is not a JSON number; write \"NaN\", \"Infinity\" or \"-Infinity\" as text", n.Value)
			}
			return json.Number(strconv.FormatFloat(f, 'g', -1, 64)), nil
		default:
			return n.Value, nil
		}
	case yaml.MappingNode:
		out := make(map[string]any, len(n.Content)/2)
		for i := 0; i+1 < len(n.Content); i += 2 {
			v, err := nodeJSON(n.Content[i+1])
			if err != nil {
				return nil, err
			}
			out[n.Content[i].Value] = v
		}
		return out, nil
	case yaml.SequenceNode:
		out := make([]any, 0, len(n.Content))
		for _, c := range n.Content {
			v, err := nodeJSON(c)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	}
	return nil, simyaml.NodeErrAt(n, "not a JSON value")
}
