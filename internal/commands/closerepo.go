package commands

import (
	"context"
	"errors"
	"fmt"
	"io"

	"proctor/internal/gitrepo"
	"proctor/internal/parallel"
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

func interruptError(err error) error {
	if gitrepo.Stopped(err) {
		return err
	}
	return errors.New(interruptedMsg)
}

func untilInterrupted(ctx context.Context, repo *gitrepo.Repo, work func()) error {
	done := make(chan struct{})
	var caught parallel.FirstPanic
	go func() {
		defer close(done)
		defer caught.Catch()
		work()
	}()
	select {
	case <-done:
		caught.Raise()
	case <-ctx.Done():
	}
	if ctx.Err() == nil {
		return nil
	}
	return interruptError(repo.Settle())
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
