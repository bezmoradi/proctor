package main

import (
	"fmt"
	"os"

	"proctor/drivers/mongodb"

	"github.com/bezmoradi/proctor/protocol"
)

func main() {
	d := mongodb.New()
	err := protocol.Serve(d)
	d.Shutdown()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
