package main

import (
	"fmt"
	"os"

	"proctor/drivers/compose"

	"github.com/bezmoradi/proctor/protocol"
)

func main() {
	if len(os.Args) == 3 && os.Args[1] == compose.WatchArg {
		os.Exit(compose.Watch(os.Args[2]))
	}
	d := compose.New()
	err := protocol.Serve(d)
	d.Shutdown()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
