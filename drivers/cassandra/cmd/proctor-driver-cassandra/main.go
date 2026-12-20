package main

import (
	"fmt"
	"os"

	"proctor/drivers/cassandra"

	"github.com/bezmoradi/proctor/protocol"
)

func main() {
	d := cassandra.New()
	err := protocol.Serve(d)
	d.Shutdown()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
