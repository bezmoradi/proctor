package main

import (
	"fmt"
	"os"

	"proctor/drivers/grpc"

	"github.com/bezmoradi/proctor/protocol"
)

func main() {
	if err := protocol.Serve(grpc.New()); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
