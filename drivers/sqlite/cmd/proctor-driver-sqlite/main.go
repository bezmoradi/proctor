package main

import (
	"fmt"
	"os"

	"proctor/drivers/sqlite"

	"github.com/bezmoradi/proctor/protocol"
)

func main() {
	if err := protocol.Serve(sqlite.New()); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
