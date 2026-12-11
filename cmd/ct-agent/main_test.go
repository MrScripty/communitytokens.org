package main

import (
	"bytes"
	"context"
	"flag"
	"io"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// TestParseArgs: flags may come before or after the enrollment code.
func TestParseArgs(t *testing.T) {
	for _, args := range [][]string{
		{"CODE", "--model", "qwen4:35b-a3b", "--server", "http://127.0.0.1:8080"},
		{"--model", "qwen4:35b-a3b", "CODE", "--server=http://127.0.0.1:8080"},
		{"--server", "http://127.0.0.1:8080", "--model=qwen4:35b-a3b", "CODE"},
	} {
		fs := flag.NewFlagSet("t", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		server, model := fs.String("server", "", ""), fs.String("model", "", "")
		pos, err := parseArgs(fs, args)
		if err != nil || !reflect.DeepEqual(pos, []string{"CODE"}) || *server != "http://127.0.0.1:8080" || *model != "qwen4:35b-a3b" {
			t.Errorf("%q: pos %q server %q model %q err %v", args, pos, *server, *model, err)
		}
	}
}

func TestRunCommands(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "config.json")
	for _, tc := range []struct {
		args        []string
		code        int
		out, errOut string
	}{
		{[]string{"enroll", "--help"}, 0, "Usage: ct-agent enroll CODE [--server URL] [--model NAME] [--config PATH]", ""},
		{[]string{"help"}, 0, "ct-agent enroll CODE", ""},
		{[]string{"version"}, 0, "ct-agent 0.1.0 (dev)\n", ""},
		{[]string{}, 2, "", "Usage:"},
		{[]string{"serve"}, 2, "", `unknown command "serve"`},
		{[]string{"enroll"}, 2, "", "Usage: ct-agent enroll CODE"},
		{[]string{"enroll", "a", "b"}, 2, "", "Usage: ct-agent enroll CODE"},
		{[]string{"run", "extra"}, 2, "", "Usage: ct-agent run"},
		{[]string{"status", "--config", missing}, 1, "Not enrolled: no configuration at " + missing, ""},
		{[]string{"run", "--config", missing}, 1, "", "ct-agent: not enrolled: no configuration at " + missing},
		{[]string{"enroll", "CODE", "--server", "http://example.com", "--config", missing}, 1, "", "must use https"},
	} {
		var out, errOut bytes.Buffer
		code := run(context.Background(), tc.args, &out, &errOut)
		if code != tc.code || !strings.Contains(out.String(), tc.out) || !strings.Contains(errOut.String(), tc.errOut) {
			t.Errorf("%q: exit %d\nstdout %q\nstderr %q", tc.args, code, out.String(), errOut.String())
		}
	}
}
