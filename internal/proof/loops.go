package proof

type LoopRules struct {
	Loop      string
	Keeps     []string
	Decreases string
}

type Loop struct {
	Number    int
	Line      string
	Called    string
	Test      []Step
	After     []Step
	Left      Expr
	Variables []Variable
	Lists     []List
}

type Turn struct {
	Loop int
	Seen
}
