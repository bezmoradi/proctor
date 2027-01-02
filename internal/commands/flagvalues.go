package commands

import (
	"encoding/csv"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/bezmoradi/proctor/protocol/duration"
)

const onlyFlag = "only"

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
		if f.Value.Type() == "duration" {
			d, err := duration.Parse(f.DefValue)
			if err != nil {
				panic(fmt.Sprintf("--%s has the default %q, which isn't a duration: %v", f.Name, f.DefValue, err))
			}
			if d != 0 {
				f.DefValue = duration.Format(d)
			}
		}
		if f.Value.Type() != "bool" {
			if f.DefValue == "[]" {
				f.DefValue = ""
			}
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
		if name == "--"+onlyFlag {
			return fmt.Sprintf("%s needs a value, got %q, so nothing was checked or run; name at least one scenario, or leave %s out to take them all", name, s, name)
		}
		return fmt.Sprintf("%s needs a value, got %q", name, s)
	}
	switch kind {
	case "stringSlice":
		items, err := csv.NewReader(strings.NewReader(s)).Read()
		if err != nil {
			return fmt.Sprintf("%s %q isn't a list of values separated by commas: a value that holds a comma or a double quote goes in double quotes, with each double quote in it written twice", name, s)
		}
		for _, item := range items {
			if strings.TrimSpace(item) == "" {
				return fmt.Sprintf("%s has an empty item in %q; give values separated by commas, or repeat the flag", name, s)
			}
		}
	case "duration":
		length := strings.TrimPrefix(s, "-")
		d, err := duration.Parse(length)
		switch {
		case err == nil && (d == 0 || length != s), err != nil && zeroNumber(length):
			return fmt.Sprintf("%s must be a positive duration, got %s", name, s)
		case err != nil:
			_, err = duration.Parse(s)
			return name + ": " + err.Error()
		}
	case "int":
		if _, err := strconv.Atoi(s); err != nil {
			if errors.Is(err, strconv.ErrRange) {
				return fmt.Sprintf("%s takes a whole number, such as 2, and %q is too large", name, s)
			}
			return fmt.Sprintf("%s takes a whole number, such as 2, got %q", name, s)
		}
	case "bool":
		if _, err := strconv.ParseBool(s); err != nil {
			return fmt.Sprintf("%s takes true or false, got %q; %s alone means true", name, s, name)
		}
	}
	return ""
}

func flagValueError(err error) error {
	var bad *pflag.InvalidValueError
	if !errors.As(err, &bad) {
		return err
	}
	if p := badFlagValue("--"+bad.GetFlag().Name, bad.GetFlag().Value.Type(), bad.GetValue()); p != "" {
		return errors.New(p)
	}
	return err
}

func zeroNumber(s string) bool {
	f, err := strconv.ParseFloat(s, 64)
	return err == nil && f == 0 && strings.Trim(s, "0123456789.") == ""
}
