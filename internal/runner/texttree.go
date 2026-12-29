package runner

import (
	"maps"
	"slices"
	"strings"
)

type textTree struct {
	root    treeNode
	starts  [256]bool
	all     []string
	longest int
}

type treeNode struct {
	text string
	ends bool
	id   int
	next []*treeNode
}

func (n *treeNode) child(first byte) (int, bool) {
	return slices.BinarySearchFunc(n.next, first, func(c *treeNode, b byte) int { return int(c.text[0]) - int(b) })
}

func (t *textTree) add(v string) {
	n, rest := &t.root, v
	for rest != "" {
		i, found := n.child(rest[0])
		if !found {
			n.next = slices.Insert(n.next, i, &treeNode{text: rest})
			n, rest = n.next[i], ""
			break
		}
		c := n.next[i]
		same := 1
		for same < len(c.text) && same < len(rest) && c.text[same] == rest[same] {
			same++
		}
		if same < len(c.text) {
			n.next[i] = &treeNode{text: c.text[:same], next: []*treeNode{c}}
			c.text = c.text[same:]
		}
		n, rest = n.next[i], rest[same:]
	}
	if n.ends || v == "" {
		return
	}
	n.ends, n.id = true, len(t.all)
	t.all = append(t.all, v)
	t.starts[v[0]] = true
	t.longest = max(t.longest, len(v))
}

func (t *textTree) addAll(texts []string) (added []string) {
	before := len(t.all)
	for _, v := range texts {
		t.add(v)
	}
	return slices.Clone(t.all[before:])
}

func (t *textTree) find(text string, visit func(at, id int)) {
	for at := range len(text) {
		if !t.starts[text[at]] {
			continue
		}
		n, end := &t.root, at
		for end < len(text) {
			i, found := n.child(text[end])
			if !found || !strings.HasPrefix(text[end:], n.next[i].text) {
				break
			}
			n = n.next[i]
			end += len(n.text)
			if n.ends {
				visit(at, n.id)
			}
		}
	}
}

func (t *textTree) in(texts ...string) []string {
	ids := map[int]bool{}
	for _, text := range texts {
		t.find(text, func(_, id int) { ids[id] = true })
	}
	found := make([]string, 0, len(ids))
	for _, id := range slices.Sorted(maps.Keys(ids)) {
		found = append(found, t.all[id])
	}
	return found
}

func (t *textTree) goesOn(begun string) bool {
	if !t.starts[begun[0]] {
		return false
	}
	n := &t.root
	for begun != "" {
		i, found := n.child(begun[0])
		if !found {
			return false
		}
		c := n.next[i]
		if len(begun) < len(c.text) {
			return strings.HasPrefix(c.text, begun)
		}
		if !strings.HasPrefix(begun, c.text) {
			return false
		}
		n, begun = c, begun[len(c.text):]
	}
	return len(n.next) > 0
}

func (t *textTree) restIn(text string, moreThan int) int {
	longest := 0
	for _, v := range t.all {
		for n := min(len(v)-1, len(text)); n > max(longest, moreThan); n-- {
			if strings.HasSuffix(v, text[:n]) {
				longest = n
			}
		}
	}
	return longest
}
