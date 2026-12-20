package lifecycle

import "fmt"

type Shortage struct {
	Asked, Limit int
	Busy, Kept   []int
}

func (s *Shortage) Error() string {
	return fmt.Sprintf("%d of instance numbers 1 to %d are free, and %d were asked for: %d held by other runs of this project and %d kept up", s.Limit-len(s.Busy)-len(s.Kept), s.Limit, s.Asked, len(s.Busy), len(s.Kept))
}
