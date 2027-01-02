//go:build unix

package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"proctor/internal/runlog"
)

const (
	turnMark = ".turn-"
	waitPoll = 250 * time.Millisecond
)

type Turn struct {
	of     string
	number int
	file   *os.File
}

func TakeTurn(ctx context.Context, of string) (*Turn, error) {
	release, err := lockSlots(ctx, filepath.Dir(of))
	if err != nil {
		return nil, err
	}
	defer release()
	standing, err := standingTurns(of)
	if err != nil {
		return nil, err
	}
	t := &Turn{of: of, number: 1}
	if len(standing) > 0 {
		t.number = standing[len(standing)-1] + 1
	}
	if t.file, err = CreateHeld(turnPath(of, t.number)); err != nil {
		return nil, fmt.Errorf("the turn to wait for %s: %w", ShownPath(of), err)
	}
	return t, nil
}

func turnPath(of string, number int) string { return of + turnMark + strconv.Itoa(number) }

func standingTurns(of string) ([]int, error) {
	entries, err := os.ReadDir(filepath.Dir(of))
	if err != nil {
		return nil, err
	}
	var standing []int
	for _, e := range entries {
		text, ok := strings.CutPrefix(e.Name(), filepath.Base(of)+turnMark)
		number, err := strconv.Atoi(text)
		if !ok || err != nil {
			continue
		}
		left, err := RemoveUnheld(turnPath(of, number))
		switch {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil:
			return nil, fmt.Errorf("a turn of another run: %w", err)
		case !left:
			standing = append(standing, number)
		}
	}
	slices.Sort(standing)
	return standing, nil
}

func (t *Turn) ahead() (int, error) {
	standing, err := standingTurns(t.of)
	if err != nil {
		return 0, err
	}
	at, found := slices.BinarySearch(standing, t.number)
	if !found {
		return 0, fmt.Errorf("the turn %s, which this run holds, was removed", ShownPath(turnPath(t.of, t.number)))
	}
	return at, nil
}

func (t *Turn) Leave() error {
	err := os.Remove(turnPath(t.of, t.number))
	t.file.Close()
	if err != nil {
		return fmt.Errorf("the turn that this run held couldn't be removed: %w", err)
	}
	return nil
}

func LockInTurn(ctx context.Context, path string, n Notice) (release func(), err error) {
	t, err := TakeTurn(ctx, path)
	if err != nil {
		return nil, err
	}
	defer func() {
		if left := t.Leave(); left != nil && err == nil {
			release()
			release, err = nil, left
		}
	}()
	began, said := time.Now(), false
	once := func() {
		if !said {
			n.Waiting()
		}
		said = true
	}
	if err := t.wait(ctx, once); err != nil {
		return nil, err
	}
	release, err = Lock(ctx, path, once)
	if err == nil && said {
		n.Over(time.Since(began))
	}
	return release, err
}

func (t *Turn) wait(ctx context.Context, waiting func()) error {
	began, last := time.Now(), 0
	for {
		ahead, err := t.aheadNow(ctx)
		if err != nil {
			return err
		}
		if ahead == 0 {
			if last > 0 {
				runlog.From(ctx).Info("first in line after a wait", "for", ShownPath(t.of), "waited_ms", time.Since(began).Milliseconds())
			}
			return nil
		}
		if ahead != last {
			last = ahead
			runlog.From(ctx).Info("waiting in line", "for", ShownPath(t.of), "ahead", ahead)
		}
		waiting()
		if err := pause(ctx); err != nil {
			return err
		}
	}
}

func (t *Turn) aheadNow(ctx context.Context) (int, error) {
	release, err := lockSlots(ctx, filepath.Dir(t.of))
	if err != nil {
		return 0, err
	}
	defer release()
	return t.ahead()
}

func pause(ctx context.Context) error {
	select {
	case <-ctx.Done():
		if errors.Is(ctx.Err(), context.Canceled) {
			return errWaitInterrupted
		}
		return ctx.Err()
	case <-time.After(waitPoll):
		return nil
	}
}
