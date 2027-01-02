package language

type translateArgs struct {
	Root     string `json:"root"`
	Function string `json:"function"`
}

type translation struct {
	Function *function `json:"function,omitempty"`
	Missing  *string   `json:"missing,omitempty"`
}

type function struct {
	Assumes  string     `json:"assumes"`
	Params   []variable `json:"params,omitempty"`
	Results  []variable `json:"results,omitempty"`
	Unread   []unread   `json:"unread,omitempty"`
	Memories []variable `json:"memories,omitempty"`
	Free     string     `json:"free,omitempty"`
	Given    []list     `json:"given,omitempty"`
	Returned []list     `json:"returned,omitempty"`
	Steps    []step     `json:"steps,omitempty"`
}

type variable struct {
	Name    string   `json:"name"`
	Type    string   `json:"type"`
	Aliases []string `json:"aliases,omitempty"`
	Unnamed bool     `json:"unnamed,omitempty"`
	Nilable bool     `json:"nilable,omitempty"`
	Within  string   `json:"within,omitempty"`
}

type unread struct {
	Name string `json:"name"`
	Is   string `json:"is"`
}

type list struct {
	Name     string   `json:"name"`
	Aliases  []string `json:"aliases,omitempty"`
	Unnamed  bool     `json:"unnamed,omitempty"`
	Within   string   `json:"within,omitempty"`
	Start    string   `json:"start"`
	Length   string   `json:"length"`
	Capacity string   `json:"capacity,omitempty"`
	Set      string   `json:"set,omitempty"`
	Most     int64    `json:"most"`
	Items    []item   `json:"items"`
	Unread   []string `json:"unread,omitempty"`
}

type item struct {
	Name     string   `json:"name,omitempty"`
	Aliases  []string `json:"aliases,omitempty"`
	Memory   string   `json:"memory"`
	Length   string   `json:"length,omitempty"`
	Text     string   `json:"text,omitempty"`
	Capacity string   `json:"capacity,omitempty"`
	Set      string   `json:"set,omitempty"`
	Most     int64    `json:"most,omitempty"`
	Items    []item   `json:"items,omitempty"`
	Unread   []string `json:"unread,omitempty"`
}

type step struct {
	Kind      string     `json:"kind"`
	File      string     `json:"file"`
	Line      int        `json:"line"`
	Targets   []variable `json:"targets,omitempty"`
	Values    []expr     `json:"values,omitempty"`
	Condition *expr      `json:"condition,omitempty"`
	Then      []step     `json:"then,omitempty"`
	Else      []step     `json:"else,omitempty"`
	Body      []step     `json:"body,omitempty"`
	Loop      *loop      `json:"loop,omitempty"`
	What      *string    `json:"what,omitempty"`
}

type loop struct {
	Line      string     `json:"line"`
	Called    string     `json:"called,omitempty"`
	Test      []step     `json:"test,omitempty"`
	After     []step     `json:"after,omitempty"`
	Left      *expr      `json:"left,omitempty"`
	Variables []variable `json:"variables,omitempty"`
	Lists     []list     `json:"lists,omitempty"`
}

type expr struct {
	Op     string  `json:"op"`
	Type   *string `json:"type,omitempty"`
	Name   *string `json:"name,omitempty"`
	Number *string `json:"number,omitempty"`
	Args   []expr  `json:"args,omitempty"`
}

type runArgs struct {
	Root     string  `json:"root"`
	Function string  `json:"function"`
	Cases    []given `json:"cases"`
}

type given struct {
	Values   []string   `json:"values"`
	Memories [][]string `json:"memories"`
}

type ran struct {
	Outcomes []outcome `json:"outcomes"`
}

type seen struct {
	Values   []string   `json:"values,omitempty"`
	Items    [][]string `json:"items,omitempty"`
	Memories [][]string `json:"memories,omitempty"`
}

type outcome struct {
	seen
	Panic *string `json:"panic,omitempty"`
	Turns []turn  `json:"turns,omitempty"`
}

type turn struct {
	Loop *int `json:"loop"`
	seen
}
