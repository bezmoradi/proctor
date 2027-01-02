package lifecycle

import "fmt"

const (
	NumbersTurn = "numbers"
	MoreTurn    = "more"
)

type Shortage struct {
	Asked, Limit int
	Busy, Kept   []int
	Ahead        int
}

func (s *Shortage) Error() string {
	return fmt.Sprintf("%d of instance numbers 1 to %d are free, and %d were asked for: %d held by other runs of this project, %d kept up, and %d runs have waited longer", s.Limit-len(s.Busy)-len(s.Kept), s.Limit, s.Asked, len(s.Busy), len(s.Kept), s.Ahead)
}
