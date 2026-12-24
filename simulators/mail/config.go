package simmail

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"proctor/simulators/simyaml"
)

const (
	MaxConfigFile   = 1 << 20
	MaxUsers        = 100
	MaxFolders      = 50
	MaxSeedMessages = 1000
	MaxAddresses    = 20
)

var (
	UserNameRE   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._%+@-]{0,127}$`)
	envNameRE    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	headerNameRE = regexp.MustCompile(`^[!-9;-~]+$`)
	addressRE    = regexp.MustCompile(`^[^\s<>()@,;:"\\]+@[A-Za-z0-9.-]+$`)
)

var SpecialUses = []string{`\All`, `\Archive`, `\Drafts`, `\Flagged`, `\Junk`, `\Sent`, `\Trash`}

type fileSpec struct {
	Version int        `yaml:"version"`
	Redact  redactSpec `yaml:"redact"`
	Users   []userSpec `yaml:"users"`
}

type redactSpec struct {
	Headers []string `yaml:"headers"`
}

type userSpec struct {
	Name        string        `yaml:"name"`
	PasswordEnv string        `yaml:"password_env"`
	Addresses   []string      `yaml:"addresses"`
	SaveSent    bool          `yaml:"save_sent"`
	Folders     []folderSpec  `yaml:"folders"`
	Messages    []MessageSpec `yaml:"messages"`
}

type folderSpec struct {
	Name       string `yaml:"name"`
	SpecialUse string `yaml:"special_use"`
}

type MessageSpec struct {
	Folder  string            `yaml:"folder" json:"folder"`
	Flags   []string          `yaml:"flags" json:"flags"`
	Date    string            `yaml:"date" json:"date"`
	From    string            `yaml:"from" json:"from"`
	To      []string          `yaml:"to" json:"to"`
	Cc      []string          `yaml:"cc" json:"cc"`
	Subject *string           `yaml:"subject" json:"subject"`
	Text    *string           `yaml:"text" json:"text"`
	HTML    *string           `yaml:"html" json:"html"`
	Headers map[string]string `yaml:"headers" json:"headers"`
	Raw     *string           `yaml:"raw" json:"raw"`
}

type Folder struct {
	Name       string
	SpecialUse string
}

type User struct {
	Name      string
	password  []byte
	Addresses []string
	SaveSent  bool
	Folders   []Folder
	seeds     []MessageSpec
}

type Config struct {
	Path          string
	SHA256        string
	Users         []*User
	byName        map[string]*User
	redactHeaders map[string]bool
}

func (c *Config) User(name string) *User {
	return c.byName[strings.ToLower(name)]
}

func (c *Config) Redacted(header string) bool {
	return c.redactHeaders[strings.ToLower(header)]
}

func (u *User) Folder(name string) (Folder, bool) {
	for _, f := range u.Folders {
		if f.Name == name || strings.EqualFold(f.Name, "INBOX") && strings.EqualFold(name, "INBOX") {
			return f, true
		}
	}
	return Folder{}, false
}

func (u *User) SentFolder() string {
	for _, f := range u.Folders {
		if f.SpecialUse == `\Sent` {
			return f.Name
		}
	}
	return ""
}

func (u *User) FolderNames() []string {
	out := make([]string, len(u.Folders))
	for i, f := range u.Folders {
		out[i] = f.Name
	}
	return out
}

func Load(path string, getenv func(string) string) (*Config, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("%s is a symbolic link; name the configuration file itself", path)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	if info.Size() > MaxConfigFile {
		return nil, fmt.Errorf("%s is larger than %d bytes", path, MaxConfigFile)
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
	c := &Config{Path: path, SHA256: hex.EncodeToString(sum[:]), byName: map[string]*User{}, redactHeaders: map[string]bool{}}
	if err := c.build(&spec, doc.Content[0], getenv); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *Config) build(spec *fileSpec, top *yaml.Node, getenv func(string) string) error {
	if top.Kind != yaml.MappingNode {
		return simyaml.NodeErrAt(top, "the configuration must be a mapping with version and users")
	}
	if spec.Version != 1 {
		return simyaml.NodeErrAt(simyaml.OrNode(simyaml.Child(top, "version"), top), "version must be 1")
	}
	for i, h := range spec.Redact.Headers {
		if !headerNameRE.MatchString(h) {
			return simyaml.NodeErrAt(simyaml.Item(simyaml.Child(simyaml.Child(top, "redact"), "headers"), i), "redact.headers: %q is not a header name", h)
		}
		c.redactHeaders[strings.ToLower(h)] = true
	}
	usersNode := simyaml.Child(top, "users")
	if len(spec.Users) == 0 {
		return simyaml.NodeErrAt(simyaml.OrNode(usersNode, top), "users must list at least one user, the accounts the application logs in as")
	}
	if len(spec.Users) > MaxUsers {
		return simyaml.NodeErrAt(usersNode, "users lists %d users; at most %d", len(spec.Users), MaxUsers)
	}
	owner := map[string]string{}
	for i := range spec.Users {
		n := simyaml.Item(usersNode, i)
		u, err := buildUser(&spec.Users[i], n, getenv)
		if err != nil {
			return err
		}
		key := strings.ToLower(u.Name)
		if _, dup := c.byName[key]; dup {
			return simyaml.NodeErrAt(simyaml.OrNode(simyaml.Child(n, "name"), n), "duplicate user %q (names are compared ignoring case)", u.Name)
		}
		for j, a := range u.Addresses {
			if other, taken := owner[a]; taken {
				return simyaml.NodeErrAt(simyaml.Item(simyaml.Child(n, "addresses"), j), "address %s is already user %s's; an address delivers to one user", a, other)
			}
			owner[a] = u.Name
		}
		c.byName[key] = u
		c.Users = append(c.Users, u)
	}
	return nil
}

func buildUser(s *userSpec, n *yaml.Node, getenv func(string) string) (*User, error) {
	at := func(key string) *yaml.Node { return simyaml.OrNode(simyaml.Child(n, key), n) }
	switch {
	case s.Name == "":
		return nil, simyaml.NodeErrAt(n, "a user needs name, the login name the application gives")
	case !UserNameRE.MatchString(s.Name):
		return nil, simyaml.NodeErrAt(at("name"), "user name %q must match ^[A-Za-z0-9][A-Za-z0-9._%%+@-]{0,127}$", s.Name)
	case s.PasswordEnv == "":
		return nil, simyaml.NodeErrAt(at("name"), "user %s needs password_env, the environment variable the sim reads its password from; a password is never written in the file", s.Name)
	case !envNameRE.MatchString(s.PasswordEnv):
		return nil, simyaml.NodeErrAt(at("password_env"), "password_env %q is not an environment variable name", s.PasswordEnv)
	}
	pw := getenv(s.PasswordEnv)
	if pw == "" {
		return nil, simyaml.NodeErrAt(at("password_env"), "user %s: environment variable %s is not set or empty; set it to the password the application logs in with", s.Name, s.PasswordEnv)
	}
	if err := simyaml.Bool(simyaml.Child(n, "save_sent"), "save_sent"); err != nil {
		return nil, err
	}
	u := &User{Name: s.Name, password: []byte(pw), SaveSent: s.SaveSent}
	if len(s.Addresses) > MaxAddresses {
		return nil, simyaml.NodeErrAt(at("addresses"), "addresses lists %d addresses; at most %d", len(s.Addresses), MaxAddresses)
	}
	for i, a := range s.Addresses {
		if !addressRE.MatchString(a) {
			return nil, simyaml.NodeErrAt(simyaml.Item(simyaml.Child(n, "addresses"), i), "%q is not a mail address such as owner@example.test", a)
		}
		u.Addresses = append(u.Addresses, strings.ToLower(a))
	}
	folders, err := buildFolders(s.Folders, simyaml.Child(n, "folders"))
	if err != nil {
		return nil, err
	}
	u.Folders = folders
	if s.SaveSent && u.SentFolder() == "" {
		return nil, simyaml.NodeErrAt(at("save_sent"), "user %s has save_sent, and none of its folders has special_use \\Sent", s.Name)
	}
	if len(s.Messages) > MaxSeedMessages {
		return nil, simyaml.NodeErrAt(at("messages"), "messages lists %d messages; at most %d", len(s.Messages), MaxSeedMessages)
	}
	for i := range s.Messages {
		m := s.Messages[i]
		mn := simyaml.Item(simyaml.Child(n, "messages"), i)
		if m.Folder == "" {
			m.Folder = "INBOX"
		}
		if _, ok := u.Folder(m.Folder); !ok {
			return nil, simyaml.NodeErrAt(simyaml.OrNode(simyaml.Child(mn, "folder"), mn), "user %s has no folder %q; its folders are %s", s.Name, m.Folder, strings.Join(u.FolderNames(), ", "))
		}
		if _, err := BuildMessage(m, time.Now()); err != nil {
			return nil, simyaml.NodeErrAt(mn, "messages[%d]: %v", i, err)
		}
		u.seeds = append(u.seeds, m)
	}
	return u, nil
}

func buildFolders(specs []folderSpec, n *yaml.Node) ([]Folder, error) {
	if len(specs) == 0 {
		return []Folder{{Name: "INBOX"}, {Name: "Sent", SpecialUse: `\Sent`}}, nil
	}
	if len(specs) > MaxFolders {
		return nil, simyaml.NodeErrAt(n, "folders lists %d folders; at most %d", len(specs), MaxFolders)
	}
	out := []Folder{{Name: "INBOX"}}
	uses := map[string]string{}
	for i, f := range specs {
		fn := simyaml.Item(n, i)
		if strings.EqualFold(f.Name, "INBOX") {
			if f.SpecialUse != "" {
				return nil, simyaml.NodeErrAt(fn, "INBOX takes no special_use")
			}
			continue
		}
		if why := CheckFolderName(f.Name); why != "" {
			return nil, simyaml.NodeErrAt(simyaml.OrNode(simyaml.Child(fn, "name"), fn), "folder %q %s", f.Name, why)
		}
		for _, o := range out {
			if o.Name == f.Name {
				return nil, simyaml.NodeErrAt(fn, "duplicate folder %q", f.Name)
			}
		}
		if f.SpecialUse != "" {
			if !slices.Contains(SpecialUses, f.SpecialUse) {
				return nil, simyaml.NodeErrAt(simyaml.OrNode(simyaml.Child(fn, "special_use"), fn), "special_use %q is not one of %s", f.SpecialUse, strings.Join(SpecialUses, " "))
			}
			if other, dup := uses[f.SpecialUse]; dup {
				return nil, simyaml.NodeErrAt(fn, "folder %s and folder %s both have special_use %s", other, f.Name, f.SpecialUse)
			}
			uses[f.SpecialUse] = f.Name
		}
		out = append(out, Folder(f))
	}
	return out, nil
}

func CheckFolderName(name string) string {
	switch {
	case name == "":
		return "can't be empty"
	case len(name) > 200:
		return "is longer than 200 bytes"
	case strings.TrimSpace(name) != name:
		return "can't start or end with a space"
	case strings.HasPrefix(name, "/") || strings.HasSuffix(name, "/") || strings.Contains(name, "//"):
		return "can't start or end with / or hold an empty level"
	}
	for _, r := range name {
		if r < 0x20 || r > 0x7e || r == '"' || r == '\\' || r == '%' || r == '*' || r == '&' {
			return `must be printable ASCII without ", \, %, * or &`
		}
	}
	return ""
}
