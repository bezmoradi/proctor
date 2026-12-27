package commands

import (
	"fmt"

	"proctor/internal/gitrepo"
	"proctor/internal/model"
	"proctor/internal/runner"
)

const (
	checkoutNotTested = "the checkout isn't the tested commit"
	checkoutLabel     = "NOT THE COMMIT"
)

type checkoutWatch struct {
	repo    *gitrepo.Repo
	tested  string
	differs string
}

func watchCheckout(bd *baseDrivers, cfg *model.Config, tested string) *checkoutWatch {
	if bd == nil {
		return nil
	}
	for _, d := range cfg.Drivers {
		if d.Repository() && d.Image == "" {
			w := &checkoutWatch{repo: bd.repo, tested: tested}
			w.look()
			return w
		}
	}
	return nil
}

func (w *checkoutWatch) look() {
	if w == nil || w.differs != "" {
		return
	}
	differs, err := checkoutDiffers(w.repo, w.tested)
	if err != nil {
		differs = "comparing the two failed: " + err.Error()
	}
	w.differs = differs
}

func (w *checkoutWatch) mark(drivers []runner.DriverInfo) {
	if w == nil {
		return
	}
	for i := range drivers {
		if d := &drivers[i]; d.Official == "" && d.Origin == runner.OriginCommand {
			d.CheckoutDiffers = w.differs
		}
	}
}

func checkoutLines(ar *authReport) [][2]string {
	var out [][2]string
	told := map[string]bool{}
	for _, d := range ar.Drivers {
		if d.CheckoutDiffers == "" || told[d.Name] {
			continue
		}
		told[d.Name] = true
		out = append(out, [2]string{checkoutLabel, fmt.Sprintf("driver %s ran on this machine, where it can read the checkout, and %s: %s; if it read the checkout, this result is for the files there, not for %s", d.Name, checkoutNotTested, d.CheckoutDiffers, ar.Provenance.TestedCommit)})
	}
	return out
}
