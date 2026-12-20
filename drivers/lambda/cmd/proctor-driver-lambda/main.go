package main

import (
	"fmt"
	"os"

	"proctor/drivers/lambda"

	"github.com/bezmoradi/proctor/protocol"
)

func main() {
	if err := protocol.Serve(lambda.New()); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
