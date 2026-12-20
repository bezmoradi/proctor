package main

import (
	"fmt"
	"os"

	"proctor/drivers/otel"

	"github.com/bezmoradi/proctor/protocol"
)

func main() {
	if err := protocol.Serve(otel.New()); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
