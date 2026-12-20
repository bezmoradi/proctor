package main

import (
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"proctor/drivers/browser"

	"github.com/bezmoradi/proctor/protocol"
)

func main() {
	if len(os.Args) == 3 && os.Args[1] == browser.KeeperArg {
		os.Exit(browser.KeepProfile(os.Args[2]))
	}
	d := browser.New()
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sig
		d.Shutdown()
		os.Exit(1)
	}()
	err := protocol.Serve(d)
	d.Shutdown()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
