package main

import (
	"fmt"
	"os"

	"proctor/drivers/totp"

	"github.com/bezmoradi/proctor/protocol"
)

func main() {
	if err := protocol.Serve(totp.New()); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
