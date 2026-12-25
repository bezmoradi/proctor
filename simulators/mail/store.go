package simmail

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"maps"
	"sort"
	"strings"
	"sync"
	"time"

	"proctor/simulators/simexpiry"
)

const (
	MaxSeedsPerCall = 100
	MaxMailboxBytes = 512 << 20
)

type Message struct {
	ID       uint64
	UID      uint32
	Flags    []string
	Internal time.Time
	Raw      []byte
	Seed     string
	part     *Part
}

func (m *Message) Part() *Part {
	if m.part == nil {
		m.part = ParsePart(m.Raw, 0, false)
	}
	return m.part
}

func (m *Message) HasFlag(f string) bool {
	for _, x := range m.Flags {
		if strings.EqualFold(x, f) {
			return true
		}
	}
	return false
}

func (m *Message) SetFlag(f string, on bool) bool {
	for i, x := range m.Flags {
		if strings.EqualFold(x, f) {
			if on {
				return false
			}
			m.Flags = append(m.Flags[:i:i], m.Flags[i+1:]...)
			return true
		}
	}
	if !on {
		return false
	}
	m.Flags = append(m.Flags, f)
	return true
}

type Mailbox struct {
	Name        string
	SpecialUse  string
	UIDValidity uint32
	UIDNext     uint32
	Messages    []*Message
}

func (b *Mailbox) Unseen() int {
	n := 0
	for _, m := range b.Messages {
		if !m.HasFlag(`\Seen`) {
			n++
		}
	}
	return n
}

type Seed struct {
	ID       string
	User     string
	Folder   string
	UIDs     []uint32
	IDs      map[uint64]bool
	Expires  time.Time
	Validity uint32
}

type Store struct {
	mu       sync.Mutex
	config   *Config
	boxes    map[string][]*Mailbox
	nextID   uint64
	validity uint32
	changed  chan struct{}
	seeds    map[string]*Seed
	expired  simexpiry.Log
	bytes    int64
}

func NewStore(c *Config, now time.Time) (*Store, error) {
	s := &Store{config: c, validity: uint32(now.Unix()), changed: make(chan struct{})}
	if err := s.load(now); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) load(now time.Time) error {
	s.boxes = map[string][]*Mailbox{}
	s.seeds, s.expired = map[string]*Seed{}, nil
	s.bytes = 0
	for _, u := range s.config.Users {
		var list []*Mailbox
		for _, f := range u.Folders {
			list = append(list, &Mailbox{Name: f.Name, SpecialUse: f.SpecialUse, UIDValidity: s.validity, UIDNext: 1})
		}
		s.boxes[strings.ToLower(u.Name)] = list
		for _, spec := range u.seeds {
			b, err := BuildMessage(spec, now)
			if err != nil {
				return fmt.Errorf("user %s: %v", u.Name, err)
			}
			s.appendLocked(s.boxLocked(u.Name, spec.Folder), b.Raw, b.Flags, b.Date, "")
		}
	}
	return nil
}

func (s *Store) Lock()   { s.mu.Lock() }
func (s *Store) Unlock() { s.mu.Unlock() }

func (s *Store) Reset(now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.validity++
	err := s.load(now)
	s.notifyLocked()
	return err
}

func (s *Store) Changed() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.changed
}

func (s *Store) notifyLocked() {
	close(s.changed)
	s.changed = make(chan struct{})
}

func (s *Store) boxLocked(user, name string) *Mailbox {
	for _, b := range s.boxes[strings.ToLower(user)] {
		if b.Name == name || strings.EqualFold(b.Name, "INBOX") && strings.EqualFold(name, "INBOX") {
			return b
		}
	}
	return nil
}

func (s *Store) BoxLocked(user, name string) *Mailbox { return s.boxLocked(user, name) }

func (s *Store) BoxesLocked(user string) []*Mailbox { return s.boxes[strings.ToLower(user)] }

func (s *Store) appendLocked(b *Mailbox, raw []byte, flags []string, date time.Time, seed string) *Message {
	s.nextID++
	m := &Message{ID: s.nextID, UID: b.UIDNext, Flags: append([]string(nil), flags...), Internal: date, Raw: raw, Seed: seed}
	b.UIDNext++
	b.Messages = append(b.Messages, m)
	s.bytes += int64(len(raw))
	return m
}

func (s *Store) AppendLocked(b *Mailbox, raw []byte, flags []string, date time.Time, seed string) (*Message, error) {
	if s.bytes+int64(len(raw)) > MaxMailboxBytes {
		return nil, fmt.Errorf("the sim's mailboxes hold %s, and it keeps at most %s", describeSize(int(s.bytes)), describeSize(MaxMailboxBytes))
	}
	m := s.appendLocked(b, raw, flags, date, seed)
	s.notifyLocked()
	return m, nil
}

func (s *Store) RemoveLocked(b *Mailbox, keep func(*Message) bool) []*Message {
	var removed []*Message
	kept := b.Messages[:0]
	for _, m := range b.Messages {
		if keep(m) {
			kept = append(kept, m)
			continue
		}
		removed = append(removed, m)
		s.bytes -= int64(len(m.Raw))
	}
	for i := len(kept); i < len(b.Messages); i++ {
		b.Messages[i] = nil
	}
	b.Messages = kept
	if len(removed) > 0 {
		s.notifyLocked()
	}
	return removed
}

func (s *Store) Deliver(user string, special string, raw []byte, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var b *Mailbox
	for _, x := range s.boxes[strings.ToLower(user)] {
		if special == "" && strings.EqualFold(x.Name, "INBOX") || special != "" && x.SpecialUse == special {
			b = x
		}
	}
	if b == nil {
		return nil
	}
	flags := []string(nil)
	if special == `\Sent` {
		flags = []string{`\Seen`}
	}
	_, err := s.AppendLocked(b, raw, flags, now.UTC().Truncate(time.Second), "")
	return err
}

func (s *Store) AddSeed(user, folder string, built []*Built, ttl time.Duration, now time.Time) (*Seed, string, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u := s.config.User(user)
	if u == nil {
		return nil, "unknown_user", fmt.Sprintf("user %q is not in the sim's configuration %s; its users are %s", user, s.config.Path, strings.Join(s.userNames(), ", "))
	}
	b := s.boxLocked(u.Name, folder)
	if b == nil {
		return nil, "unknown_folder", fmt.Sprintf("user %s has no folder %q in the sim's configuration %s; its folders are %s", u.Name, folder, s.config.Path, strings.Join(u.FolderNames(), ", "))
	}
	size := int64(0)
	for _, m := range built {
		size += int64(len(m.Raw))
	}
	if s.bytes+size > MaxMailboxBytes {
		return nil, "too_large", fmt.Sprintf("the sim's mailboxes hold %s, and it keeps at most %s", describeSize(int(s.bytes)), describeSize(MaxMailboxBytes))
	}
	tag := make([]byte, 8)
	_, _ = rand.Read(tag)
	sd := &Seed{ID: "seed-" + hex.EncodeToString(tag), User: u.Name, Folder: b.Name, IDs: map[uint64]bool{}, Expires: now.Add(ttl), Validity: b.UIDValidity}
	for _, m := range built {
		msg := s.appendLocked(b, m.Raw, m.Flags, m.Date, sd.ID)
		sd.UIDs = append(sd.UIDs, msg.UID)
		sd.IDs[msg.ID] = true
	}
	s.seeds[sd.ID] = sd
	s.notifyLocked()
	return sd, "", ""
}

func (s *Store) userNames() []string {
	out := make([]string, 0, len(s.config.Users))
	for _, u := range s.config.Users {
		out = append(out, u.Name)
	}
	return out
}

func (s *Store) RemoveSeed(id string, now time.Time) (messages int, removed bool, expired simexpiry.Log) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireLocked(now)
	messages, removed = s.removeSeedLocked(id)
	return messages, removed, maps.Clone(s.expired)
}

func (s *Store) removeSeedLocked(id string) (int, bool) {
	sd, ok := s.seeds[id]
	if !ok {
		return 0, false
	}
	delete(s.seeds, id)
	n := 0
	for _, b := range s.boxes[strings.ToLower(sd.User)] {
		n += len(s.RemoveLocked(b, func(m *Message) bool { return m.Seed != id }))
	}
	return n, true
}

func (s *Store) Expire(now time.Time) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.expireLocked(now)
}

func (s *Store) expireLocked(now time.Time) []string {
	var gone []string
	for id, sd := range s.seeds {
		if !now.Before(sd.Expires) {
			gone = append(gone, id)
		}
	}
	sort.Strings(gone)
	for _, id := range gone {
		s.expired.Note(id, s.seeds[id].Expires)
		s.removeSeedLocked(id)
	}
	return gone
}

func (s *Store) SeedList() []map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []map[string]any{}
	ids := make([]string, 0, len(s.seeds))
	for id := range s.seeds {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		sd := s.seeds[id]
		out = append(out, map[string]any{"id": sd.ID, "user": sd.User, "folder": sd.Folder, "uids": sd.UIDs, "expires_at": sd.Expires.UTC().Format(time.RFC3339)})
	}
	return out
}
