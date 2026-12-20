package main

import (
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"proctor/drivers/fake"

	"github.com/bezmoradi/proctor/protocol"
)

func main() {
	signal.Notify(make(chan os.Signal, 1), os.Interrupt, syscall.SIGTERM)
	d := fake.New()
	err := protocol.Serve(d)
	d.Shutdown()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
