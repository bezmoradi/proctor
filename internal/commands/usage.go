package commands

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/spf13/cobra"
)

func noArgs(_ *cobra.Command, args []string) error {
	if len(args) == 0 {
		return nil
	}
	return fmt.Errorf("takes no arguments, got %s", quotedArgs(args))
}

func atMostOneArg(name string) cobra.PositionalArgs {
	return func(_ *cobra.Command, args []string) error {
		if len(args) <= 1 {
			return nil
		}
		return fmt.Errorf("takes at most one argument, %s, got %d: %s", name, len(args), quotedArgs(args))
	}
}

func subcommandArgs(cmd *cobra.Command, args []string) error {
	if len(args) == 0 {
		return nil
	}
	if msg := blankArg(args[:1]); msg != "" {
		return errors.New(msg)
	}
	return errors.New(noCommand(cmd, args[0]))
}

func noCommand(parent *cobra.Command, name string) string {
	msg := fmt.Sprintf("no command %q", name)
	if s := suggestion(parent, name, ""); s != "" {
		msg += "; " + s
	}
	return msg
}

func suggestion(parent *cobra.Command, name, prefix string) string {
	parent.SuggestionsMinimumDistance = max(1, utf8.RuneCountInString(name)/typosPerLetters)
	s := parent.SuggestionsFor(name)
	for i := range s {
		s[i] = prefix + s[i]
	}
	return didYouMean(s)
}

func didYouMean(s []string) string {
	switch len(s) {
	case 0:
		return ""
	case 1:
		return "did you mean " + s[0] + "?"
	}
	return "did you mean " + strings.Join(s[:len(s)-1], ", ") + " or " + s[len(s)-1] + "?"
}

func otherCase(ids, known []string) []string {
	var out []string
	for _, k := range known {
		for _, id := range ids {
			if k != id && strings.EqualFold(k, id) && !slices.Contains(out, k) {
				out = append(out, k)
			}
		}
	}
	return out
}

func quotedArgs(args []string) string {
	q := make([]string, len(args))
	for i, a := range args {
		q[i] = fmt.Sprintf("%q", a)
	}
	return strings.Join(q, " ")
}

const typosPerLetters = 3

func checkArgs(root *cobra.Command, stderr io.Writer) {
	root.InitDefaultCompletionCmd()
	for _, c := range root.Commands() {
		if c.Name() == "completion" {
			c.RunE = parentHelp(stderr)
			for _, shell := range c.Commands() {
				shell.Args = noArgs
			}
		}
	}
	checkSubcommandArgs(root)
}

func checkSubcommandArgs(cmd *cobra.Command) {
	if cmd.HasSubCommands() {
		cmd.Args = subcommandArgs
	}
	for _, sub := range cmd.Commands() {
		checkSubcommandArgs(sub)
	}
}

const helpWidth = 96

func writeUsage(c *cobra.Command) error {
	var b strings.Builder
	b.WriteString("Usage:")
	if c.Runnable() {
		b.WriteString("\n  " + c.UseLine())
	}
	var subs []*cobra.Command
	for _, s := range c.Commands() {
		if s.IsAvailableCommand() || s.Name() == "help" {
			subs = append(subs, s)
		}
	}
	if len(subs) > 0 {
		b.WriteString("\n  " + c.CommandPath() + " [command]")
	}
	if c.HasExample() {
		b.WriteString("\n\nExamples:\n" + c.Example)
	}
	if len(subs) > 0 {
		b.WriteString("\n\nAvailable Commands:")
		for _, s := range subs {
			fmt.Fprintf(&b, "\n  %-*s %s", s.NamePadding(), s.Name(), s.Short)
		}
	}
	if c.HasAvailableLocalFlags() {
		b.WriteString("\n\nFlags:\n" + strings.TrimRight(c.LocalFlags().FlagUsagesWrapped(helpWidth), " \n"))
	}
	if len(subs) > 0 {
		fmt.Fprintf(&b, "\n\nUse \"%s [command] --help\" for more information about a command.", c.CommandPath())
	}
	b.WriteString("\n")
	_, err := io.WriteString(c.OutOrStderr(), b.String())
	return err
}
