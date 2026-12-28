package runner

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/bezmoradi/proctor/protocol"
	"proctor/internal/model"
)

const (
	officialBrowser   = "browser"
	screenshotOp      = "screenshot"
	screenshotTimeout = 5 * time.Second
	screenshotTries   = 100
)

func (r *Runner) screenshot(ctx context.Context, ref model.StepRef, st model.Step, sr StepResult, hs *handleSet) StepResult {
	if r.opt.Screenshots == "" || (sr.Result != Fail && sr.Result != Error) || ctx.Err() != nil {
		return sr
	}
	name, _, _ := model.SplitDo(st.Do)
	h := r.sess.hosts[name]
	if h == nil || h.official != officialBrowser || h.repo || h.stopped != "" || h.dead {
		return sr
	}
	label := st.On
	if label == "" {
		label = st.As
	}
	open := hs.open[label]
	if label == "" || open == nil || open.h != h {
		return sr
	}
	if sr.Evidence == nil {
		sr.Evidence = &Evidence{}
	}
	path, err := r.takeScreenshot(ctx, h, open.id, ref, st, sr)
	if err != nil {
		sr.Evidence.ScreenshotError = err.Error()
		return sr
	}
	sr.Evidence.Screenshot = path
	return sr
}

func (r *Runner) takeScreenshot(ctx context.Context, h *host, handle string, ref model.StepRef, st model.Step, sr StepResult) (string, error) {
	cctx, cancel := context.WithTimeout(ctx, screenshotTimeout+callMargin)
	defer cancel()
	var res protocol.CallResult
	p := protocol.CallParams{Op: screenshotOp, Handle: handle, DeadlineMS: screenshotTimeout.Milliseconds()}
	if err := r.sess.withStderr(h.client, h.client.Call(cctx, protocol.MethodCall, p, &res)); err != nil {
		if brokenClient(err) {
			r.markDead(h)
		}
		return "", fmt.Errorf("the browser driver took no screenshot: %s", asProtocolError(err).Message)
	}
	fact, _ := res.Fact.(map[string]any)
	text, _ := fact["png"].(string)
	png, err := base64.StdEncoding.DecodeString(text)
	if err != nil || len(png) == 0 {
		return "", errors.New("the browser driver's screenshot isn't a base64 PNG")
	}
	parts := []string{r.runID}
	if ref.Scenario != "" {
		parts = append(parts, ref.Scenario)
	} else {
		parts = append(parts, ref.Phase)
	}
	if sr.Case != "" {
		parts = append(parts, sr.Case)
	}
	if ref.Phase != "" && ref.Phase != "steps" && ref.Scenario != "" {
		parts = append(parts, ref.Phase)
	}
	parts = append(parts, st.ID)
	for i, s := range parts {
		parts[i] = fileSegment(s)
	}
	stem := filepath.Join(r.opt.Screenshots, strings.Join(parts, "-"))
	for n := 1; n <= screenshotTries; n++ {
		path := stem + ".png"
		if n > 1 {
			path = fmt.Sprintf("%s-%d.png", stem, n)
		}
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("writing the screenshot: %v", err)
		}
		_, werr := f.Write(png)
		if cerr := f.Close(); werr == nil {
			werr = cerr
		}
		if werr != nil {
			return "", fmt.Errorf("writing the screenshot: %w", errors.Join(werr, os.Remove(path)))
		}
		return path, nil
	}
	return "", fmt.Errorf("writing the screenshot: %s.png and %d numbered copies exist already", stem, screenshotTries-1)
}

func fileSegment(s string) string {
	var b strings.Builder
	for _, c := range s {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '.', c == '_', c == '-':
			b.WriteRune(c)
		default:
			b.WriteByte('_')
		}
		if b.Len() >= 64 {
			break
		}
	}
	out := strings.TrimLeft(b.String(), ".")
	if out == "" {
		return "_"
	}
	return out
}
