package discover

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"

	"proctor/internal/model"
)

const (
	classAscii   = "ascii"
	classUnicode = "unicode"
	classControl = "control"
	classSpaces  = "spaces"
)

const (
	unicodeFrom     rune = 0xA0
	simplestUnicode rune = 'é'
)

var simplestOfLength = [utf8.UTFMax + 1]rune{2: simplestUnicode, 3: '€', 4: '😀'}

type value struct {
	text  []rune
	num   int64
	index int
	file  *fileValue
	items []value
}

func (v value) same(w value) bool {
	return v.num == w.num && v.index == w.index && v.file == w.file && slices.Equal(v.text, w.text) && slices.EqualFunc(v.items, w.items, value.same)
}

type column struct {
	name   string
	dom    model.Domain
	file   *fileSource
	asText bool
	each   *column
	hints  []int64
}

func (c *column) item() *column {
	if c.each == nil {
		c.each = &column{name: c.name, dom: *c.dom.List.Of}
	}
	return c.each
}

func (c *column) listOf(g *gen, n int, same bool) value {
	it := c.item()
	items := make([]value, n)
	first := it.random(g)
	for i := range items {
		if same {
			items[i] = first
			continue
		}
		items[i] = it.random(g)
	}
	return value{items: items}
}

const (
	minInt64 = -1 << 63
	maxInt64 = 1<<63 - 1
)

func (c *column) targets(g *gen, mined int) []func(*gen) value {
	var out []func(*gen) value
	switch d := c.dom; {
	case d.Int != nil:
		lo, hi := *d.Int.Min, *d.Int.Max
		var nums []int64
		add := func(v int64, ok bool) {
			if ok && v >= lo && v <= hi && !slices.Contains(nums, v) {
				nums = append(nums, v)
			}
		}
		add(lo, true)
		add(hi, true)
		for _, b := range d.Int.Boundaries {
			add(b, true)
			add(b-1, b > minInt64)
			add(b+1, b < maxInt64)
		}
		add(nearestZero(lo, hi), true)
		declared := len(nums)
		for _, b := range c.hints {
			add(b, true)
		}
		nums = nums[:min(len(nums), declared+mined)]
		for _, v := range nums {
			out = append(out, func(*gen) value { return value{num: v} })
		}
	case d.Text != nil:
		lo, hi := *d.Text.Min, *d.Text.Max
		var lengths []int
		for _, n := range []int{lo, lo + 1, hi, hi - 1} {
			if n >= lo && n <= hi && !slices.Contains(lengths, n) {
				lengths = append(lengths, n)
			}
		}
		for _, n := range lengths {
			out = append(out, func(g *gen) value {
				return value{text: textOf(g, n, []string{d.Text.Classes[g.intn(len(d.Text.Classes))]})}
			})
		}
		if hi > 0 {
			for _, cls := range d.Text.Classes {
				out = append(out, func(g *gen) value { return value{text: textOf(g, g.smallLength(max(lo, 1), hi), []string{cls})} })
			}
		}
	case d.Enum != nil:
		for i := range d.Enum.Values {
			out = append(out, func(*gen) value { return value{index: i} })
		}
	case d.File != nil:
		edits := *d.File.Edits
		out = append(out, func(g *gen) value { return value{file: c.file.edited(g, 1)} })
		if edits > 1 {
			out = append(out, func(g *gen) value { return value{file: c.file.edited(g, edits)} })
		}
	case d.List != nil:
		lo, hi := *d.List.Min, *d.List.Max
		var lengths []int
		for _, n := range []int{lo, hi} {
			if !slices.Contains(lengths, n) {
				lengths = append(lengths, n)
			}
		}
		for _, n := range lengths {
			out = append(out, func(g *gen) value { return c.listOf(g, n, false) })
		}
		if hi >= 2 {
			n := max(lo, min(hi, duplicateLength))
			out = append(out, func(g *gen) value { return c.listOf(g, n, true) })
		}
	}
	if len(out) > 1 {
		k := g.intn(len(out))
		out = append(out[k:], out[:k]...)
	}
	return out
}

const duplicateLength = 4

func nearestZero(lo, hi int64) int64 {
	switch {
	case lo > 0:
		return lo
	case hi < 0:
		return hi
	}
	return 0
}

func (c *column) random(g *gen) value {
	switch d := c.dom; {
	case d.Int != nil:
		return value{num: g.between(*d.Int.Min, *d.Int.Max)}
	case d.Text != nil:
		var classes []string
		for len(classes) == 0 {
			for _, cls := range d.Text.Classes {
				if g.intn(2) == 0 {
					classes = append(classes, cls)
				}
			}
		}
		return value{text: textOf(g, g.smallLength(*d.Text.Min, *d.Text.Max), classes)}
	case d.Enum != nil:
		return value{index: g.intn(len(d.Enum.Values))}
	case d.List != nil:
		n := g.smallLength(*d.List.Min, *d.List.Max)
		if n < 2 || g.intn(2) == 0 {
			return c.listOf(g, n, false)
		}
		it := c.item()
		pool := make([]value, 1+g.intn(3))
		for i := range pool {
			pool[i] = it.random(g)
		}
		items := make([]value, n)
		for i := range items {
			items[i] = pool[g.intn(len(pool))]
		}
		return value{items: items}
	}
	return value{file: c.file.edited(g, 1+g.intn(*c.dom.File.Edits))}
}

func textOf(g *gen, n int, classes []string) []rune {
	out := make([]rune, n)
	if n == 0 {
		return out
	}
	var chars []string
	for _, cls := range classes {
		if cls != classSpaces {
			chars = append(chars, cls)
		}
	}
	if len(chars) == 0 {
		for i := range out {
			out[i] = ' '
		}
		return out
	}
	for i := range out {
		out[i] = charOf(g, chars[g.intn(len(chars))], i)
	}
	first, last := 0, n
	if len(chars) < len(classes) {
		switch g.intn(3) {
		case 0:
			out[0], first = ' ', 1
		case 1:
			out[n-1], last = ' ', n-1
		default:
			out[0], out[n-1], first, last = ' ', ' ', 1, n-1
		}
	}
	if room := last - first; room > 0 {
		start := g.intn(room)
		for k, cls := range chars {
			if k >= room {
				break
			}
			at := first + (start+k)%room
			out[at] = charOf(g, cls, at)
		}
	}
	return out
}

func charOf(g *gen, class string, at int) rune {
	switch class {
	case classUnicode:
		switch at % 3 {
		case 0:
			return unicodeFrom + rune(g.intn(int(0x800-unicodeFrom)))
		case 1:
			r := rune(0x800 + g.intn((0xD800-0x800)+(0xFFFE-0xE000)))
			if r >= 0xD800 {
				r += 0xE000 - 0xD800
			}
			return r
		}
		return rune(0x10000 + g.intn(0x100000))
	case classControl:
		return controlChar(g.intn(controlCount))
	}
	return rune(0x21 + g.intn(0x7F-0x21))
}

const controlCount = 65

func controlChar(i int) rune {
	switch {
	case i < 32:
		return rune(i)
	case i == 32:
		return 0x7F
	}
	return rune(0x80 + i - 33)
}

func controlChars() []rune {
	out := make([]rune, controlCount)
	for i := range out {
		out[i] = controlChar(i)
	}
	return out
}

func isControl(r rune) bool { return r < 0x20 || r == 0x7F || (r >= 0x80 && r <= 0x9F) }

func isAscii(r rune) bool { return r > 0x20 && r < 0x7F }

func (c *column) hits(v value) []string {
	d := c.dom
	var out []string
	hit := func(name string) { out = append(out, c.name+"."+name) }
	switch {
	case d.Int != nil:
		if v.num == *d.Int.Min {
			hit("min")
		}
		if v.num == *d.Int.Max {
			hit("max")
		}
		if slices.Contains(d.Int.Boundaries, v.num) {
			hit("boundaries")
		}
	case d.Text != nil:
		n := len(v.text)
		if n == 0 && *d.Text.Min == 0 {
			hit("empty")
		}
		if n == *d.Text.Min {
			hit("min")
		}
		if n == *d.Text.Max {
			hit("max")
		}
		for _, cls := range d.Text.Classes {
			if textHas(v.text, cls) {
				hit(cls)
			}
		}
	case d.Enum != nil:
		hit(enumHit + strconv.Itoa(v.index))
	case d.File != nil:
		if len(v.file.edits) > 0 {
			hit("edited")
		}
	case d.List != nil:
		n := len(v.items)
		if n == 0 && *d.List.Min == 0 {
			hit("empty")
		}
		if n == *d.List.Min {
			hit("min")
		}
		if n == *d.List.Max {
			hit("max")
		}
		if c.hasDuplicates(v) {
			hit("duplicates")
		}
	}
	return out
}

func (c *column) hasDuplicates(v value) bool {
	seen := map[string]bool{}
	for _, x := range v.items {
		k := x.key()
		if seen[k] {
			return true
		}
		seen[k] = true
	}
	return false
}

func (v value) key() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%q %d %d [", string(v.text), v.num, v.index)
	for _, x := range v.items {
		b.WriteString(x.key())
		b.WriteByte(',')
	}
	b.WriteByte(']')
	return b.String()
}

const enumHit = "each#"

func textHas(t []rune, class string) bool {
	switch class {
	case classSpaces:
		return len(t) > 0 && (t[0] == ' ' || t[len(t)-1] == ' ')
	case classControl:
		return slices.ContainsFunc(t, isControl)
	case classUnicode:
		return slices.ContainsFunc(t, func(r rune) bool { return r >= unicodeFrom })
	}
	return slices.ContainsFunc(t, isAscii)
}

func (c *column) cell(v value, path string, written bool) (*yaml.Node, error) {
	form := func(s string) string { return s }
	if written {
		form = literal
	}
	switch d := c.dom; {
	case d.Int != nil && c.asText:
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: strconv.FormatInt(v.num, 10), Style: yaml.DoubleQuotedStyle}, nil
	case d.Int != nil:
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: strconv.FormatInt(v.num, 10)}, nil
	case d.Text != nil:
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: form(string(v.text))}, nil
	case d.Enum != nil:
		return copyNode(&d.Enum.Values[v.index]), nil
	case d.List != nil && c.asText:
		text, err := c.listJSON(v)
		if err != nil {
			return nil, fmt.Errorf("column %s: its list couldn't be written as JSON text: %w", c.name, err)
		}
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: form(text), Style: yaml.SingleQuotedStyle}, nil
	case d.List != nil:
		n := &yaml.Node{Kind: yaml.SequenceNode, Style: yaml.FlowStyle}
		for _, x := range v.items {
			item, err := c.item().cell(x, "", written)
			if err != nil {
				return nil, err
			}
			n.Content = append(n.Content, item)
		}
		return n, nil
	}
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: path}, nil
}

func literal(s string) string {
	var b strings.Builder
	dollars := 0
	for _, r := range s {
		if r == '$' {
			dollars++
			continue
		}
		n := dollars
		if r == '{' {
			n *= 2
		}
		b.WriteString(strings.Repeat("$", n))
		dollars = 0
		b.WriteRune(r)
	}
	b.WriteString(strings.Repeat("$", dollars))
	return b.String()
}

func (c *column) listJSON(v value) (string, error) {
	items := make([]any, len(v.items))
	for i, x := range v.items {
		p, err := c.item().plain(x)
		if err != nil {
			return "", err
		}
		items[i] = p
	}
	data, err := json.Marshal(items)
	return string(data), err
}

func copyNode(n *yaml.Node) *yaml.Node {
	out := &yaml.Node{Kind: n.Kind, Tag: n.Tag, Value: n.Value, Style: n.Style}
	for _, c := range n.Content {
		out.Content = append(out.Content, copyNode(c))
	}
	return out
}

func (c *column) candidates(v value) func(k int) (value, bool) {
	switch d := c.dom; {
	case d.Int != nil:
		t := nearestZero(*d.Int.Min, *d.Int.Max)
		down := v.num > t
		gap := uint64(t) - uint64(v.num)
		if down {
			gap = uint64(v.num) - uint64(t)
		}
		return func(k int) (value, bool) {
			if k >= 64 || gap>>uint(k) == 0 {
				return value{}, false
			}
			step := gap >> uint(k)
			if down {
				return value{num: int64(uint64(v.num) - step)}, true
			}
			return value{num: int64(uint64(v.num) + step)}, true
		}
	case d.Text != nil:
		return c.textCandidates(v.text)
	case d.Enum != nil:
		return func(k int) (value, bool) {
			if k >= v.index {
				return value{}, false
			}
			return value{index: k}, true
		}
	case d.List != nil:
		return c.listCandidates(v.items)
	}
	return func(k int) (value, bool) {
		if len(v.file.edits) < 2 || k >= len(v.file.edits) {
			return value{}, false
		}
		return value{file: c.file.apply(slices.Delete(slices.Clone(v.file.edits), k, k+1))}, true
	}
}

func (c *column) size(v value) [2]uint64 {
	switch d := c.dom; {
	case d.Int != nil:
		t := nearestZero(*d.Int.Min, *d.Int.Max)
		if v.num > t {
			return [2]uint64{uint64(v.num) - uint64(t)}
		}
		return [2]uint64{uint64(t) - uint64(v.num)}
	case d.Text != nil:
		return [2]uint64{uint64(len(v.text)), uint64(len(string(v.text)))}
	case d.Enum != nil:
		return [2]uint64{uint64(v.index)}
	case d.List != nil:
		var sum uint64
		for _, x := range v.items {
			sum += c.item().size(x)[0]
		}
		return [2]uint64{uint64(len(v.items)), sum}
	case v.file == nil:
		return [2]uint64{}
	}
	return [2]uint64{uint64(len(v.file.edits))}
}

func (c *column) textCandidates(t []rune) func(k int) (value, bool) {
	lo, n := *c.dom.Text.Min, len(t)
	simpler := c.simplerChars
	plain := func(s []rune) []rune {
		for i, r := range s {
			if opts := simpler(r); len(opts) > 0 {
				s[i] = opts[0]
			}
		}
		return s
	}
	tries := []func() []rune{
		func() []rune { return plain(slices.Clone(t[:lo])) },
		func() []rune { return plain(slices.Clone(t)) },
		func() []rune { return slices.Clone(t[:max(lo, n/2)]) },
	}
	for i, r := range t {
		opts := simpler(r)
		if o, ok := c.sameLength(r); ok {
			opts = append([]rune{o}, slices.DeleteFunc(opts, func(x rune) bool { return x == o })...)
		}
		for _, o := range opts {
			tries = append(tries, func() []rune {
				s := slices.Clone(t)
				s[i] = o
				return s
			})
		}
	}
	if n > lo {
		for i := 0; i+1 < n; i++ {
			if o, ok := c.joined(t[i], t[i+1]); ok {
				tries = append(tries, func() []rune {
					s := slices.Delete(slices.Clone(t), i+1, i+2)
					s[i] = o
					return s
				})
			}
		}
		for i := range t {
			tries = append(tries, func() []rune { return slices.Delete(slices.Clone(t), i, i+1) })
		}
	}
	return func(k int) (value, bool) {
		if k >= len(tries) {
			return value{}, false
		}
		return value{text: tries[k]()}, true
	}
}

func (c *column) simplerChars(r rune) []rune {
	if r == ' ' || isControl(r) {
		return nil
	}
	var out []rune
	if slices.Contains(c.dom.Text.Classes, classAscii) && r != 'a' {
		out = append(out, 'a')
	}
	if slices.Contains(c.dom.Text.Classes, classUnicode) && r >= unicodeFrom && r != simplestUnicode {
		out = append(out, simplestUnicode)
	}
	return out
}

func (c *column) sameLength(r rune) (rune, bool) {
	if r < unicodeFrom || !slices.Contains(c.dom.Text.Classes, classUnicode) {
		return 0, false
	}
	o := simplestOfLength[utf8.RuneLen(r)]
	return o, o != r
}

func (c *column) joined(a, b rune) (rune, bool) {
	if !slices.Contains(c.dom.Text.Classes, classUnicode) || a == ' ' || b == ' ' || isControl(a) || isControl(b) {
		return 0, false
	}
	n := utf8.RuneLen(a) + utf8.RuneLen(b)
	if n > utf8.UTFMax {
		return 0, false
	}
	return simplestOfLength[n], true
}

func (c *column) listCandidates(items []value) func(k int) (value, bool) {
	lo, n := *c.dom.List.Min, len(items)
	it := c.item()
	var tries []func() []value
	if n > lo {
		tries = append(tries, func() []value { return slices.Clone(items[:lo]) })
	}
	tries = append(tries, func() []value {
		out := slices.Clone(items)
		for i, x := range out {
			if v, ok := it.candidates(x)(0); ok {
				out[i] = v
			}
		}
		return out
	})
	if it.dom.Int != nil {
		tries = append(tries, it.together(items)...)
	}
	if half := max(lo, n/2); half < n {
		tries = append(tries, func() []value { return slices.Clone(items[:half]) })
	}
	if n > lo {
		for i := range items {
			tries = append(tries, func() []value { return slices.Delete(slices.Clone(items), i, i+1) })
		}
	}
	type itemTry struct{ item, k int }
	var found []itemTry
	at, next, nextK := 0, func(int) (value, bool) { return value{}, false }, 0
	itemTryAt := func(k int) (itemTry, bool) {
		for len(found) <= k && at < n {
			if nextK == 0 {
				next = it.candidates(items[at])
			}
			if _, ok := next(nextK); ok {
				found = append(found, itemTry{at, nextK})
				nextK++
				continue
			}
			at, nextK = at+1, 0
		}
		if k >= len(found) {
			return itemTry{}, false
		}
		return found[k], true
	}
	return func(k int) (value, bool) {
		if k >= len(tries) {
			t, ok := itemTryAt(k - len(tries))
			if !ok {
				return value{}, false
			}
			v, _ := it.candidates(items[t.item])(t.k)
			out := slices.Clone(items)
			out[t.item] = v
			return value{items: out}, true
		}
		return value{items: tries[k]()}, true
	}
}

func (c *column) together(items []value) []func() []value {
	t := nearestZero(*c.dom.Int.Min, *c.dom.Int.Max)
	dist := func(x int64) uint64 {
		if x > t {
			return uint64(x) - uint64(t)
		}
		return uint64(t) - uint64(x)
	}
	var least uint64
	moving := 0
	for _, x := range items {
		if d := dist(x.num); d > 0 {
			moving++
			if least == 0 || d < least {
				least = d
			}
		}
	}
	if moving < 2 {
		return nil
	}
	toward := func(x int64, by uint64) int64 {
		switch {
		case x > t:
			return int64(uint64(x) - by)
		case x < t:
			return int64(uint64(x) + by)
		}
		return x
	}
	move := func(by func(uint64) uint64) func() []value {
		return func() []value {
			out := slices.Clone(items)
			for i, x := range out {
				out[i] = value{num: toward(x.num, by(dist(x.num)))}
			}
			return out
		}
	}
	var out []func() []value
	if least > 1 {
		out = append(out, move(func(d uint64) uint64 { return min(d, least-1) }))
	}
	return append(out, move(func(d uint64) uint64 { return d / 2 }))
}
