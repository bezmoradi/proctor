package commands

import (
	"errors"
	"fmt"
	"io"

	"proctor/internal/gitrepo"
)

func closeRepo(repo *gitrepo.Repo, stderr io.Writer) {
	if err := repo.Close(); err != nil {
		fmt.Fprintf(stderr, "proctor: %s\n", safe(err.Error()))
	}
}

func openRefusal(err error) string {
	return "-r: " + err.Error() + "; this command reads Git, so give -r a folder inside a Git repository"
}

func commitRule(err error) string {
	if _, ok := errors.AsType[*gitrepo.MissingCommitError](err); ok {
		return "INT-08"
	}
	return "INT-09"
}
