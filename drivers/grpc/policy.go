package grpc

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/bufbuild/protocompile"
	"github.com/bufbuild/protocompile/linker"
	"github.com/bufbuild/protocompile/reporter"
	_ "google.golang.org/genproto/googleapis/api/annotations"
	_ "google.golang.org/genproto/googleapis/rpc/errdetails"
	_ "google.golang.org/genproto/googleapis/rpc/status"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/duration"
	"github.com/bezmoradi/proctor/protocol/schema"
	"github.com/bezmoradi/proctor/protocol/simprobe"
)

const (
	protoRootKey  = "proto_root"
	protosKey     = "protos"
	protoFilesKey = "proto_files"
	methodPrefix  = "methods: "
	wildcard      = "*"
	maxTargets    = 16
	maxProtos     = 200
	compileWait   = 30 * time.Second
)

type entry struct {
	Kind        string   `json:"kind"`
	Targets     []string `json:"targets"`
	Destructive bool     `json:"destructive"`
}

type health struct {
	Service string `json:"service"`
}

type policy struct {
	ProtoRoot  string            `json:"proto_root"`
	Protos     []string          `json:"protos"`
	ProtoFiles map[string]string `json:"proto_files"`
	Methods    map[string]*entry `json:"methods"`
	Health     *health           `json:"health"`
	SimTarget  bool              `json:"sim_target"`
}

type schemaSet struct {
	files    linker.Files
	services map[string]protoreflect.ServiceDescriptor
	types    *typeResolver
}

func methodKey(key string) string { return methodPrefix + key }

func (e *entry) reported(fallback string) []string {
	if len(e.Targets) > 0 {
		return e.Targets
	}
	return []string{fallback}
}

func parsePolicy(raw any) (policy, *schemaSet, error) {
	var msgs []string
	bad := func(format string, args ...any) {
		msgs = append(msgs, "policy: "+fmt.Sprintf(format, args...))
	}
	empty := &schemaSet{services: map[string]protoreflect.ServiceDescriptor{}, types: &typeResolver{}}
	if raw == nil {
		return policy{}, empty, nil
	}
	if found := schema.Check(PolicySchema, raw); len(found) > 0 {
		for _, m := range found {
			bad("%s", m)
		}
		return policy{}, nil, ruleError(msgs, PolicyRule)
	}
	var pol policy
	if err := protocol.Decode(raw, &pol); err != nil {
		return policy{}, nil, ruleError([]string{"policy: " + err.Error()}, PolicyRule)
	}
	if _, err := simprobe.Allowed(raw); err != nil {
		bad("%s", strings.TrimPrefix(err.Error(), "policy: "))
	}
	set := empty
	switch {
	case len(pol.Protos) == 0 && len(pol.Methods) > 0:
		bad("methods needs protos: the .proto files, inside the protected folder, that define the methods it declares, such as protos: [orders/v1/orders.proto]")
	case len(pol.Protos) > maxProtos:
		bad("protos names %d files; at most %d are allowed", len(pol.Protos), maxProtos)
	case len(pol.Protos) > 0:
		compiled, problems := compileProtos(pol)
		for _, p := range problems {
			bad("%s", p)
		}
		if compiled != nil {
			set = compiled
		}
	}
	if pol.Health != nil && pol.Health.Service != "" && nameProblem(pol.Health.Service) != "" {
		bad("health.service %q %s", pol.Health.Service, nameProblem(pol.Health.Service))
	}
	if len(pol.Methods) > MaxEntries {
		bad("methods declares %d entries; at most %d are allowed", len(pol.Methods), MaxEntries)
	}
	protosOK := len(msgs) == 0
	for _, key := range slices.Sorted(maps.Keys(pol.Methods)) {
		at := "methods." + key
		if why := set.keyProblem(key); why != "" && protosOK {
			bad("%s %s", at, why)
		}
		checkEntry(bad, at, pol.Methods[key])
	}
	if len(msgs) > 0 {
		return policy{}, nil, ruleError(msgs, PolicyRule)
	}
	return pol, set, nil
}

func compileProtos(pol policy) (*schemaSet, []string) {
	var msgs []string
	if pol.ProtoRoot != "" {
		if why := relProblem(pol.ProtoRoot); why != "" {
			return nil, []string{fmt.Sprintf("%s %q %s", protoRootKey, pol.ProtoRoot, why)}
		}
	}
	seen := map[string]bool{}
	for i, name := range pol.Protos {
		switch why := relProblem(name); {
		case why != "":
			msgs = append(msgs, fmt.Sprintf("protos[%d] %q %s", i, name, why))
		case !strings.HasSuffix(name, ".proto"):
			msgs = append(msgs, fmt.Sprintf("protos[%d] %q doesn't end in .proto; name only .proto files", i, name))
		case seen[name]:
			msgs = append(msgs, fmt.Sprintf("protos names %q twice", name))
		case !hasKey(pol.ProtoFiles, name):
			msgs = append(msgs, fmt.Sprintf("protos[%d] %q wasn't passed to the driver; Proctor reads each file the policy names from %s and passes it in %s, so this proctor build or command didn't read it (%s)", i, name, rootShown(pol.ProtoRoot), protoFilesKey, PolicyRule))
		}
		seen[name] = true
	}
	for name := range pol.ProtoFiles {
		if !seen[name] {
			msgs = append(msgs, fmt.Sprintf("%s holds %q, which protos doesn't name; %s is set by Proctor from protos, never written in proctor.yaml", protoFilesKey, name, protoFilesKey))
		}
	}
	if len(msgs) > 0 {
		return nil, msgs
	}
	var compileErrs []string
	rep := reporter.NewReporter(func(err reporter.ErrorWithPos) error {
		compileErrs = append(compileErrs, err.Error())
		if len(compileErrs) >= 10 {
			return err
		}
		return nil
	}, nil)
	std := protocompile.WithStandardImports(&protocompile.SourceResolver{Accessor: protocompile.SourceAccessorFromMap(pol.ProtoFiles)})
	resolver := protocompile.ResolverFunc(func(p string) (protocompile.SearchResult, error) {
		if r, err := std.FindFileByPath(p); err == nil {
			return r, nil
		}
		if fd, err := protoregistry.GlobalFiles.FindFileByPath(p); err == nil {
			return protocompile.SearchResult{Desc: fd}, nil
		}
		return protocompile.SearchResult{}, fmt.Errorf("it is neither among the files protos names, relative to %s, nor one the driver has built in (google/protobuf/*.proto, google/api/annotations.proto, google/api/http.proto, google/rpc/status.proto, google/rpc/error_details.proto); add it to protos", rootShown(pol.ProtoRoot))
	})
	compiler := protocompile.Compiler{
		Resolver: resolver,
		Reporter: rep,
	}
	ctx, cancel := context.WithTimeout(context.Background(), compileWait)
	defer cancel()
	files, err := compiler.Compile(ctx, pol.Protos...)
	if err != nil {
		if len(compileErrs) == 0 {
			compileErrs = append(compileErrs, err.Error())
		}
		out := make([]string, 0, len(compileErrs))
		for _, e := range compileErrs {
			out = append(out, fmt.Sprintf("the protos don't compile: %s", e))
		}
		if errors.Is(err, context.DeadlineExceeded) {
			out = append(out, fmt.Sprintf("compiling the protos took longer than %s", duration.Format(compileWait)))
		}
		return nil, out
	}
	set := &schemaSet{files: files, services: map[string]protoreflect.ServiceDescriptor{}, types: &typeResolver{files: files.AsResolver()}}
	for _, f := range files {
		svcs := f.Services()
		for i := 0; i < svcs.Len(); i++ {
			s := svcs.Get(i)
			set.services[string(s.FullName())] = s
		}
	}
	if len(set.services) == 0 {
		return nil, []string{"the files protos names define no service, so no method could be called"}
	}
	return set, nil
}

func hasKey(m map[string]string, k string) bool {
	_, ok := m[k]
	return ok
}

func rootShown(root string) string {
	if root == "" {
		return "the protected folder"
	}
	return "the protected folder's " + root + "/"
}

func relProblem(p string) string {
	switch {
	case p == "":
		return "is empty"
	case strings.Contains(p, "${"):
		return "refers to a value; write the path, since Proctor reads the file before the run"
	case strings.HasPrefix(p, "/"):
		return "is absolute; give a path relative to the protected folder"
	case strings.Contains(p, "\\") || strings.ContainsFunc(p, unicode.IsControl):
		return "holds a backslash or a control character"
	case path.Clean(p) != p || p == "." || strings.HasPrefix(p, "../") || p == "..":
		return "isn't a clean relative path inside the protected folder"
	}
	return ""
}

func (s *schemaSet) serviceNames() string {
	if len(s.services) == 0 {
		return "they define none"
	}
	return "they define " + strings.Join(slices.Sorted(maps.Keys(s.services)), ", ")
}

func (s *schemaSet) keyProblem(key string) string {
	svc, method, ok := strings.Cut(key, "/")
	if !ok || svc == "" || method == "" || strings.Contains(method, "/") {
		return "must be <package>.<Service>/<Method>, or <package>.<Service>/* for every method of the service, such as orders.v1.Orders/GetOrder"
	}
	if why := nameProblem(svc); why != "" {
		return fmt.Sprintf("names service %q, which %s", svc, why)
	}
	sd := s.services[svc]
	if sd == nil {
		return fmt.Sprintf("names service %s, which the protos don't define (%s)", svc, s.serviceNames())
	}
	if method == wildcard {
		return ""
	}
	if sd.Methods().ByName(protoreflect.Name(method)) == nil {
		return fmt.Sprintf("names method %s, which service %s doesn't have (it has %s)", method, svc, methodNames(sd))
	}
	return ""
}

func methodNames(sd protoreflect.ServiceDescriptor) string {
	ms := sd.Methods()
	names := make([]string, 0, ms.Len())
	for i := 0; i < ms.Len(); i++ {
		names = append(names, string(ms.Get(i).Name()))
	}
	return strings.Join(names, ", ")
}

func nameProblem(name string) string {
	switch {
	case name == "":
		return "is empty"
	case strings.Contains(name, "${"):
		return "holds ${...}; write it as the protos name it"
	case strings.ContainsAny(name, " \t/") || strings.ContainsFunc(name, unicode.IsControl):
		return "holds a space, a / or a control character"
	case strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".") || strings.Contains(name, ".."):
		return "isn't a fully qualified name, such as orders.v1.Orders"
	}
	return ""
}

func checkEntry(bad func(string, ...any), at string, e *entry) {
	if e == nil {
		bad("%s needs kind: act or observe", at)
		return
	}
	switch {
	case e.Kind == protocol.KindAct && len(e.Targets) == 0:
		bad("%s acts, so it needs targets: the names of what it changes, such as targets: [orders], which a later read of one of them checks (EXE-07)", at)
	case e.Destructive && e.Kind != protocol.KindAct:
		bad("%s is destructive but observes; only an act can be destructive, so drop destructive or make it an act", at)
	case len(e.Targets) > maxTargets:
		bad("%s has %d targets; at most %d are allowed", at, len(e.Targets), maxTargets)
	}
	seen := map[string]bool{}
	for i, t := range e.Targets {
		switch {
		case strings.TrimSpace(t) == "":
			bad("%s.targets[%d] is empty", at, i)
		case strings.ContainsAny(t, " \t") || strings.ContainsFunc(t, unicode.IsControl):
			bad("%s.targets[%d] %q holds a space or a control character", at, i, t)
		case strings.Contains(t, "${"):
			bad("%s.targets[%d] %q holds ${...}; a target is a fixed name", at, i, t)
		case strings.HasPrefix(t, "/") || strings.HasSuffix(t, "/") || strings.Contains(t, "//"):
			bad("%s.targets[%d] %q has an empty / segment", at, i, t)
		case seen[t]:
			bad("%s.targets names %q twice", at, t)
		}
		seen[t] = true
	}
}

func (p policy) entryFor(svc, method string) (string, *entry) {
	key := svc + "/" + method
	if e := p.Methods[key]; e != nil {
		return key, e
	}
	key = svc + "/" + wildcard
	if e := p.Methods[key]; e != nil {
		return key, e
	}
	return "", nil
}

func (p policy) declared() string {
	if len(p.Methods) == 0 {
		return "it declares none"
	}
	return "it declares " + strings.Join(slices.Sorted(maps.Keys(p.Methods)), ", ")
}

type typeResolver struct {
	files linker.Resolver
}

func (r *typeResolver) FindMessageByName(name protoreflect.FullName) (protoreflect.MessageType, error) {
	if r.files != nil {
		if mt, err := r.files.FindMessageByName(name); err == nil {
			return mt, nil
		}
	}
	return protoregistry.GlobalTypes.FindMessageByName(name)
}

func (r *typeResolver) FindMessageByURL(url string) (protoreflect.MessageType, error) {
	if r.files != nil {
		if mt, err := r.files.FindMessageByURL(url); err == nil {
			return mt, nil
		}
	}
	return protoregistry.GlobalTypes.FindMessageByURL(url)
}

func (r *typeResolver) FindExtensionByName(field protoreflect.FullName) (protoreflect.ExtensionType, error) {
	if r.files != nil {
		if xt, err := r.files.FindExtensionByName(field); err == nil {
			return xt, nil
		}
	}
	return protoregistry.GlobalTypes.FindExtensionByName(field)
}

func (r *typeResolver) FindExtensionByNumber(message protoreflect.FullName, field protoreflect.FieldNumber) (protoreflect.ExtensionType, error) {
	if r.files != nil {
		if xt, err := r.files.FindExtensionByNumber(message, field); err == nil {
			return xt, nil
		}
	}
	return protoregistry.GlobalTypes.FindExtensionByNumber(message, field)
}
