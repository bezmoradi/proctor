package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const raceTool = "race"

func race(ctx context.Context, args []string) (int, error) {
	only := strings.Join(project.race, ",")
	args, err := parse(raceTool, args, func(f *flag.FlagSet) { f.StringVar(&only, "only", only, "") })
	if err != nil {
		return 0, err
	}
	if len(args) > 0 {
		return 0, errUsage
	}
	if only == "" {
		return 0, errors.New("this project names no scenarios for it; give -only")
	}
	if err := changedSince(ctx); err != nil {
		return 0, err
	}
	tmp, remove, err := temporary()
	if err != nil {
		return 0, err
	}
	defer remove()
	c, err := newCopy(ctx, raceTool, "HEAD", "HEAD", tmp, filepath.Join(tmp, "data"), project.programs)
	if err != nil {
		return 0, err
	}
	c.flags = "-race"
	code, err := c.finish(ctx, exitClean, c.runWhole(ctx, []string{"--only", only}))
	raced, readErr := c.printRaces()
	switch err = errors.Join(err, readErr); {
	case raced:
		if err != nil {
			fmt.Fprintf(os.Stderr, "measure: %v\n", err)
		}
		fmt.Println("Go's race detector found a data race in a program the scenarios ran; it is above.")
		return exitFindings, nil
	case err != nil || code != exitClean:
		return code, err
	}
	all, err := c.examine()
	if err != nil {
		return 0, err
	}
	printTallies(all)
	if len(project.withoutRace) > 0 {
		fmt.Printf("Built without the race detector, so not checked: %s\n", strings.Join(project.withoutRace, ", "))
	}
	return clean(ctx, "No data race in what these scenarios ran."), nil
}

func (c *copied) runWhole(ctx context.Context, args []string) error {
	if err := c.begin(ctx); err != nil {
		return err
	}
	e, _, err := c.during(ctx, idle, args)
	if err != nil {
		return err
	}
	for _, name := range []string{".out", ".err"} {
		said, err := os.ReadFile(c.said + name)
		if err != nil {
			return err
		}
		fmt.Printf("%s", said)
	}
	if failed(e) {
		return fmt.Errorf("the run ended with %s", e)
	}
	return nil
}

func (c *copied) printRaces() (bool, error) {
	raced := false
	var unread error
	for _, program := range c.programs {
		paths, err := c.found(program, "races.*")
		if err != nil {
			return raced, err
		}
		for _, path := range paths {
			about, err := os.Stat(path)
			if err != nil {
				return raced, err
			}
			if about.Size() == 0 {
				continue
			}
			raced = true
			text, err := os.ReadFile(path)
			if err != nil {
				unread = errors.Join(unread, fmt.Errorf("%s has a data race, and what the detector wrote about it can't be read: %w", program, err))
				continue
			}
			fmt.Printf("\n%s:\n%s", program, text)
		}
	}
	return raced, unread
}
