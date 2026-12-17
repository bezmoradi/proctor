package commands

import (
	"fmt"
	"io"

	"proctor/internal/gitrepo"
)

func closeRepo(repo *gitrepo.Repo, stderr io.Writer) {
	if err := repo.Close(); err != nil {
		fmt.Fprintf(stderr, "proctor: %s\n", safe(err.Error()))
	}
}
