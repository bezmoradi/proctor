package commands

import (
	"errors"
	"fmt"
	"io"

	"proctor/internal/gitrepo"
)

func closeRepo(repo *gitrepo.Repo, who string, stderr io.Writer) {
	if err := repo.Close(); err != nil {
		fmt.Fprintf(stderr, "%s: %s\n", who, safe(err.Error()))
	}
}

func openCode(err error) int {
	if gitrepo.Stopped(err) {
		return exitError
	}
	return exitInvalid
}

func openRefusal(err error) string {
	if _, ok := errors.AsType[*gitrepo.VersionError](err); ok || gitrepo.Stopped(err) {
		return err.Error()
	}
	_, plain := errors.AsType[*gitrepo.NotRepositoryError](err)
	_, noFolder := errors.AsType[*gitrepo.NoFolderError](err)
	if plain || noFolder {
		return "-r: " + err.Error() + "; this command reads Git, so give -r a folder inside a Git repository"
	}
	return "-r: " + err.Error() + "; Proctor can't read that repository until git status works in that folder"
}

func commitRule(err error) string {
	if _, ok := errors.AsType[*gitrepo.MissingCommitError](err); ok {
		return "INT-08"
	}
	return "INT-09"
}
