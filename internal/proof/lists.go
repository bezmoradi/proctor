package proof

import "math/big"

type Memory []*big.Int

type Case struct {
	Values   []*big.Int
	Memories []Memory
}

type List struct {
	Name     string
	Aliases  []string
	Unnamed  bool
	Within   string
	Before   string
	Start    string
	Length   string
	Capacity string
	Set      string
	Items    []Item
	Unread   []string
	Most     int64
}

type Item struct {
	Name     string
	Aliases  []string
	Memory   string
	Length   string
	Text     string
	Capacity string
	Set      string
	Items    []Item
	Unread   []string
	Most     int64
}

type Seen struct {
	Values   []*big.Int
	Items    []Memory
	Memories []Memory
}
