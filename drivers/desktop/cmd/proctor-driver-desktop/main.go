package main

import (
	"fmt"
	"os"

	"proctor/drivers/desktop"

	"github.com/bezmoradi/proctor/protocol"
)

func main() {
	d := desktop.New()
	err := protocol.Serve(d)
	d.Stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
