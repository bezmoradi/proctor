package commands

import (
	"encoding/csv"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

const refusesFlagValuesItself = "proctor.refuses-flag-values-itself"

type givenValue struct {
	pflag.Value
	given []string
}

func (v *givenValue) Set(s string) error {
	v.given = append(v.given, s)
	return v.Value.Set(s)
}

func recordGivenValues(cmd *cobra.Command) {
	cmd.Flags().VisitAll(func(f *pflag.Flag) {
		if f.Value.Type() != "bool" {
			f.Value = &givenValue{Value: f.Value}
		}
	})
	for _, sub := range cmd.Commands() {
		recordGivenValues(sub)
	}
}

func badFlagValues(cmd *cobra.Command) string {
	var problems []string
	cmd.Flags().Visit(func(f *pflag.Flag) {
		v, ok := f.Value.(*givenValue)
		if !ok {
			return
		}
		for _, s := range v.given {
			if p := badFlagValue("--"+f.Name, f.Value.Type(), s); p != "" {
				problems = append(problems, p)
				return
			}
		}
	})
	return strings.Join(problems, "; ")
}

func blankArg(args []string) string {
	for i, a := range args {
		if strings.TrimSpace(a) == "" {
			return fmt.Sprintf("argument %d needs a value, got %q", i+1, a)
		}
	}
	return ""
}

func badFlagValue(name, kind, s string) string {
	if strings.TrimSpace(s) == "" {
		return fmt.Sprintf("%s needs a value, got %q", name, s)
	}
	switch kind {
	case "stringSlice":
		items, err := csv.NewReader(strings.NewReader(s)).Read()
		if err != nil {
			return fmt.Sprintf("%s %q isn't a list of values separated by commas: %v", name, s, err)
		}
		for _, item := range items {
			if strings.TrimSpace(item) == "" {
				return fmt.Sprintf("%s has an empty item in %q; give values separated by commas, or repeat the flag", name, s)
			}
		}
	case "duration":
		d, err := time.ParseDuration(s)
		switch {
		case err != nil:
			return fmt.Sprintf("%s %q isn't a duration: %v", name, s, err)
		case d <= 0:
			return fmt.Sprintf("%s must be a positive duration, got %s", name, d)
		}
	}
	return ""
}
