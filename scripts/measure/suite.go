package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
)

func (c *copied) released(args ...string) program {
	return program{
		args: append([]string{"proctor"}, args...),
		dir:  c.source,
		env: []string{
			"PROCTOR_NO_UPDATE_CHECK=1", reportsTo + "=" + c.data, "GOFLAGS=" + strings.TrimSpace(os.Getenv("GOFLAGS")+" "+c.flags),
		},
		out:     c.said + ".out",
		err:     c.said + ".err",
		patient: true,
	}
}

func startSuite(ctx context.Context, c *copied) error {
	up := c.released("env", "up", "--json", "-c", project.config)
	e, err := up.run(ctx)
	if err != nil {
		return err
	}
	text, err := os.ReadFile(up.out)
	if err != nil {
		return err
	}
	var report struct {
		Errors    []string `json:"errors"`
		Instances struct {
			Runs []struct {
				Index int  `json:"index"`
				Kept  bool `json:"kept"`
			} `json:"runs"`
		} `json:"instances"`
	}
	if err := json.Unmarshal(text, &report); err != nil || failed(e) || len(report.Instances.Runs) != 1 || !report.Instances.Runs[0].Kept {
		said, readErr := os.ReadFile(up.err)
		return errors.Join(fmt.Errorf("proctor env up ended with %s\n%s\n%s", e, strings.Join(report.Errors, "\n"), tail(said)), err, readErr)
	}
	c.instance = strconv.Itoa(report.Instances.Runs[0].Index)
	return nil
}

func suiteWork(ctx context.Context, c *copied, args []string) (ended, error) {
	return c.released(append([]string{"run", "--no-progress", "-c", project.config, "--reuse-instance", c.instance, "--report", c.said + ".json"}, args...)...).run(ctx)
}

func stopSuite(ctx context.Context, c *copied) error {
	if c.instance == "" {
		return nil
	}
	down := c.released("env", "down", "--instance", c.instance, "-c", project.config)
	down.out, down.err = c.said+".down.out", c.said+".down.err"
	e, err := down.run(ctx)
	if err != nil {
		return err
	}
	if failed(e) {
		said, err := os.ReadFile(down.err)
		return errors.Join(fmt.Errorf("proctor env down ended with %s, so something of instance %s may still run\n%s", e, c.instance, tail(said)), err)
	}
	return nil
}
