#!/bin/sh
tmp=$(mktemp -d) || exit 9
. proctor/environments/selfcheck/prove/lib.sh
project overlaps
code <<'G'
type Queue struct {
	small [4]int
	items []int
}

func (q *Queue) Take() int {
	items := q.items
	*q = Queue{}
	return items[0]
}

type Small struct{ arr [1]int }

func (s *Small) Reset(x []int) int {
	*s = Small{}
	return x[0]
}

func (s *Small) Clear() { *s = Small{} }

func (s *Small) ByCall(x []int) int {
	s.Clear()
	return x[0]
}

func (s *Small) ByCopy(o Small, x []int) int {
	*s = o
	return x[0]
}

type grid struct{ cells [2][2]int }

type Board struct {
	grid
	turn int
}

func (b *Board) Embedded(row []int) int {
	b.grid = grid{}
	return row[0]
}

func (b *Board) Rows(rows []Cell, x int) int {
	b.turn = x
	return rows[0].n
}

type Cell struct{ n int }

type Sheet struct{ cells [2]Cell }

type Shelf struct {
	n     int
	cells [2]Cell
}

func (s *Sheet) Cells(row []Cell) int {
	*s = Sheet{}
	return row[0].n
}

type Row struct {
	n    int
	nums [2]int
}

func Item(r []Row, x []int) int {
	r[0] = Row{}
	return x[0]
}

func Swap(r []Row, x []int) int {
	r[0], r[1] = r[1], r[0]
	return x[0]
}

func Copy(r []Row, x []int) int {
	copy(r, r[1:])
	return x[0]
}

func Clear(r []Row, x []int) int {
	clear(r)
	return x[0]
}

func Append(r []Row, x []int) int {
	r = append(r[:0], Row{})
	return x[0] + len(r)
}

func Loop(r []Row, x []int) int {
	for i := range r {
		r[i] = Row{}
	}
	return x[0]
}

func Field(r []Row, x []int) int {
	r[0].n = 5
	return x[0]
}

func Bytes(r []Row, x []byte) byte {
	r[0] = Row{}
	return x[0]
}

func Local(r Row, x []int) int {
	r = Row{n: 1}
	q := r
	q = Row{}
	return x[0] + q.n
}

func Made(n int, x []int) int {
	r := make([]Row, 2)
	r[0] = Row{n: n}
	r = append(r, Row{})
	return x[0] + r[0].n
}

func ItemCopy(r []Row, x []int) int {
	r[0] = r[1]
	return x[0]
}

type Mark struct{ on bool }

func (m Mark) Reset(r []Row, x []int) int { return setRow(r, x) }

func setRow(r []Row, x []int) int {
	r[0] = Row{}
	return x[0]
}

type Holder struct {
	rows []Row
	nums []int
}

func (h *Holder) Fields() int {
	h.rows[0] = Row{}
	return h.nums[0]
}

type ID int

type Number = int

type Named struct {
	ids     [2]ID
	numbers [2]Number
}

func (n *Named) IDs(ids []ID) ID {
	*n = Named{}
	return ids[0]
}

func (n *Named) Numbers(x []int) int {
	*n = Named{}
	return x[0]
}

type Lists struct{ nums []int }

func InItems(l []Lists, s *Small) int {
	*s = Small{}
	return l[0].nums[0]
}

func ToNumber(p *int, r []Row) int {
	r[0] = Row{}
	return *p
}

func ToItem(c *Cell, s []Shelf) int {
	s[0] = Shelf{}
	return c.n
}

func TwoPointers(c *Cell, s *Sheet) int {
	*s = Sheet{}
	return c.n
}

func Assigned(q, o *Queue) int {
	items := q.items
	*q = *o
	return items[0]
}

func (q *Queue) Sliced() int {
	s := q.small[:]
	*q = Queue{}
	return s[0]
}

var closed = []int{7, 8}

func (s *Small) Package() int {
	*s = Small{}
	return closed[0]
}

type Plain struct {
	n     int
	items []int
}

func (p *Plain) Take() int {
	items := p.items
	*p = Plain{}
	return items[0]
}

func Plains(p []Cell, x []int) int {
	p[0] = Cell{}
	return x[0]
}
G
rules <<'Y'
  - { id: QUEUE, name: the array in the struct that holds the list, function: calc.Queue.Take, requires: ["q != nil", "len(q.items) > 0"], ensures: ["result == q.items[0]"] }
  - { id: ONLY-ARRAY, name: a struct that holds nothing but an array, function: calc.Small.Reset, requires: ["s != nil", "len(x) > 0"], ensures: ["result == x[0]"] }
  - { id: KEPT, name: a list that nothing seems to write, function: calc.Small.Reset, requires: ["s != nil", "len(x) > 0"], ensures: ["every(i, 0, len(x), after(x)[i] == x[i])"] }
  - { id: BY-CALL, name: a write in a function it calls, function: calc.Small.ByCall, requires: ["s != nil", "len(x) > 0"], ensures: ["result == x[0]"] }
  - { id: BY-COPY, name: a write of another struct, function: calc.Small.ByCopy, requires: ["s != nil", "len(x) > 0"], ensures: ["result == x[0]"] }
  - { id: EMBEDDED, name: an embedded struct with an array of arrays, function: calc.Board.Embedded, requires: ["b != nil", "len(row) > 0"], ensures: ["result == row[0]"] }
  - { id: STRUCTS, name: an array of structs, function: calc.Sheet.Cells, requires: ["s != nil", "len(row) > 0"], ensures: ["result == row[0].n"] }
  - { id: ITEM, name: an item of a list, function: calc.Item, requires: ["len(r) > 0", "len(x) > 0"], ensures: ["result == x[0]"] }
  - { id: SWAP, name: two items that change places, function: calc.Swap, requires: ["len(r) > 1", "len(x) > 0"], ensures: ["result == x[0]"] }
  - { id: COPY, name: a copy, function: calc.Copy, requires: ["len(r) > 1", "len(x) > 0"], ensures: ["result == x[0]"] }
  - { id: CLEAR, name: a clear, function: calc.Clear, requires: ["len(r) > 0", "len(x) > 0"], ensures: ["result == x[0]"] }
  - { id: APPEND, name: an append in place, function: calc.Append, requires: ["len(r) > 0", "len(x) > 0", "x[0] < 9"], ensures: ["result == x[0] + 1"] }
  - { id: LOOP, name: a loop over the items, function: calc.Loop, requires: ["len(x) > 0"], ensures: ["result == x[0]"] }
  - { id: ITEM-COPY, name: an item written over another, function: calc.ItemCopy, requires: ["len(r) > 1", "len(x) > 0"], ensures: ["result == x[0]"] }
  - { id: CALLEE-ITEM, name: an item written in a function it calls, function: calc.Mark.Reset, requires: ["len(r) > 0", "len(x) > 0"], ensures: ["result == x[0]"] }
  - { id: TWO-FIELDS, name: two lists in one struct, function: calc.Holder.Fields, requires: ["h != nil", "len(h.rows) > 0", "len(h.nums) > 0"], ensures: ["result == h.nums[0]"] }
  - { id: NAMED, name: an array of a named type, function: calc.Named.IDs, requires: ["n != nil", "len(ids) > 0"], ensures: ["result == ids[0]"] }
  - { id: ALIAS, name: an array of an alias, function: calc.Named.Numbers, requires: ["n != nil", "len(x) > 0"], ensures: ["result == x[0]"] }
  - { id: LIST-IN-ITEM, name: a list in an item of a list, function: calc.InItems, requires: ["s != nil", "len(l) > 0", "len(l[0].nums) > 0"], ensures: ["result == l[0].nums[0]"] }
  - { id: TO-NUMBER, name: a pointer to a number in an item, function: calc.ToNumber, requires: ["p != nil", "len(r) > 0"], ensures: ["true"] }
  - { id: TO-ITEM, name: a pointer into an array of an item, function: calc.ToItem, requires: ["c != nil", "len(s) > 0"], ensures: ["result == c.n"] }
  - { id: TWO-POINTERS, name: a pointer into the struct behind another one, function: calc.TwoPointers, requires: ["c != nil", "s != nil"], ensures: ["result == c.n"] }
  - { id: ASSIGNED, name: a struct written from another pointer, function: calc.Assigned, requires: ["q != nil", "o != nil", "len(q.items) > 0"], ensures: ["result == q.items[0]"] }
  - { id: SLICED, name: a list the function makes of the array itself, function: calc.Queue.Sliced, requires: ["q != nil"], ensures: ["result == 0"] }
  - { id: PACKAGE, name: a list of the package stays proven, function: calc.Small.Package, requires: ["s != nil"], ensures: ["result == 7"] }
  - { id: FIELD, name: a field beside the array stays proven, function: calc.Field, requires: ["len(r) > 0", "len(x) > 0"], ensures: ["result == x[0]"] }
  - { id: OTHER-FIELD, name: a field of the struct behind the pointer stays proven, function: calc.Board.Rows, requires: ["b != nil", "len(rows) > 0"], ensures: ["result == rows[0].n"] }
  - { id: OTHER-TYPE, name: a list of another type stays proven, function: calc.Bytes, requires: ["len(r) > 0", "len(x) > 0"], ensures: ["result == x[0]"] }
  - { id: LOCAL, name: a struct of the function's own stays proven, function: calc.Local, requires: ["len(x) > 0"], ensures: ["result == x[0]"] }
  - { id: MADE, name: a list of the function's own stays proven, function: calc.Made, requires: ["len(x) > 0", "x[0] == 1", "n == 2"], ensures: ["result == 3"] }
  - { id: PLAIN, name: a struct without an array stays proven, function: calc.Plain.Take, requires: ["p != nil", "len(p.items) > 0"], ensures: ["result == p.items[0]"] }
  - { id: PLAINS, name: items without an array stay proven, function: calc.Plains, requires: ["len(p) > 0", "len(x) > 0"], ensures: ["result == x[0]"] }
Y
prove
