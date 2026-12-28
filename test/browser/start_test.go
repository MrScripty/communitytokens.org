package browser

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

const (
	chromeAnswers = 30 * time.Second // for Chrome to start and open its first tab; it takes about a second
	chromeTries   = 2
)

// startChrome starts Chrome with one tab for t, which may use it for life. On a busy computer Chrome
// now and then starts and never answers. chromedp then waits as long as its context lives, so a start
// that takes longer than chromeAnswers is ended and tried once more.
func startChrome(t *testing.T, life time.Duration, opts []chromedp.ExecAllocatorOption) context.Context {
	t.Helper()
	ctx, end, err := openChrome(life, chromeAnswers, opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(end)
	return ctx
}

func openChrome(life, answers time.Duration, opts []chromedp.ExecAllocatorOption) (ctx context.Context, end func(), err error) {
	for range chromeTries {
		actx, stopChrome := chromedp.NewExecAllocator(context.Background(), opts...)
		tctx, closeTab := chromedp.NewContext(actx)
		lctx, stop := context.WithTimeout(tctx, life)
		end = func() { stop(); closeTab(); stopChrome() }
		// The timer ends the start alone: a context with this limit would end Chrome with it later.
		late := time.AfterFunc(answers, stop)
		err = chromedp.Do(lctx)
		if late.Stop() && err == nil {
			return lctx, end, nil
		}
		if err == nil {
			err = context.DeadlineExceeded // it answered as the timer fired, which ended its context
		}
		end()
	}
	return nil, nil, err
}

// TestChromeThatNeverAnswers: a Chrome that starts and stays silent is ended after its time and
// started once more, and then the test hears of it. It needs no Chrome.
func TestChromeThatNeverAnswers(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	silent, starts := filepath.Join(dir, "chrome"), filepath.Join(dir, "starts")
	script := "#!/bin/sh\necho start >>'" + starts + "'\nexec sleep 60\n"
	if err := os.WriteFile(silent, []byte(script), 0o700); err != nil { //nolint:gosec // the test runs this file, so it has to be executable
		t.Fatal(err)
	}
	began := time.Now()
	_, _, err := openChrome(time.Minute, 2*time.Second, []chromedp.ExecAllocatorOption{chromedp.ExecPath(silent)})
	if err == nil {
		t.Fatal("a Chrome that never answered counts as started")
	}
	if took := time.Since(began); took > 30*time.Second {
		t.Errorf("giving up took %s", took)
	}
	log, _ := os.ReadFile(starts) //nolint:gosec // a path of this test's own
	if got := strings.Count(string(log), "start"); got != chromeTries {
		t.Errorf("Chrome was started %d times, want %d", got, chromeTries)
	}
}
