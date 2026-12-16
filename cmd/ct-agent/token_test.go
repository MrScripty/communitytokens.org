package main

import (
	"bytes"
	"context"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/past5/communitytokens.org/internal/agent"
)

// stubAgents stands in for run and enroll, records the environment each got, and reads standard
// input from in.
func stubAgents(t *testing.T, in io.Reader) *[]agent.Env {
	var seen []agent.Env
	runAgent = func(_ context.Context, env agent.Env) error {
		seen = append(seen, env)
		return nil
	}
	enrollAgent = func(_ context.Context, env agent.Env, _, _, _ string) error {
		seen = append(seen, env)
		return nil
	}
	stdin = in
	t.Cleanup(func() { runAgent, enrollAgent, stdin = agent.Run, agent.Enroll, nil })
	return &seen
}

// TestTokenStdin: run --token-stdin reads the box token from the first line of standard input,
// trimmed, and hands it to the agent. An empty line, a value that is no box token, or a second
// token flag stops run before it starts, and no message repeats what standard input held.
func TestTokenStdin(t *testing.T) {
	config := filepath.Join(t.TempDir(), "config.json")
	for _, tc := range []struct {
		name   string
		args   []string
		in     string
		code   int
		token  string
		errOut string
	}{
		{"first line", []string{"run", "--token-stdin", "--config", config}, "ctt_fromstdin\nignored\n", 0, "ctt_fromstdin", ""},
		{"trimmed", []string{"run", "--token-stdin", "--config", config}, "  ctt_fromstdin \r\n", 0, "ctt_fromstdin", ""},
		{"no newline", []string{"run", "--token-stdin", "--config", config}, "ctt_fromstdin", 0, "ctt_fromstdin", ""},
		{"enroll", []string{"enroll", "CODE", "--token-stdin", "--config", config}, "ctt_fromstdin\n", 0, "ctt_fromstdin", ""},
		{"empty", []string{"run", "--token-stdin", "--config", config}, "", 1, "",
			"--token-stdin: standard input held no box token on its first line"},
		{"blank line", []string{"run", "--token-stdin", "--config", config}, "\nctt_second\n", 1, "",
			"--token-stdin: standard input held no box token on its first line"},
		{"another secret", []string{"run", "--token-stdin", "--config", config}, "ctk_secretkey\n", 1, "",
			"--token-stdin: the first line of standard input is no box token; box tokens start with ctt_"},
		{"space inside", []string{"run", "--token-stdin", "--config", config}, "ctt_a b\n", 1, "",
			"--token-stdin: the first line of standard input is no box token; box tokens start with ctt_"},
		{"both flags", []string{"run", "--token-stdin", "--token-fd", "3", "--config", config}, "ctt_fromstdin\n", 2, "",
			"pass the box token with one of --token-stdin and --token-fd"},
		{"not on status", []string{"status", "--token-stdin"}, "", 2, "", "flag provided but not defined: -token-stdin"},
		{"not on configure", []string{"configure", "--token-stdin"}, "", 2, "", "flag provided but not defined: -token-stdin"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			seen := stubAgents(t, strings.NewReader(tc.in))
			var out, errOut bytes.Buffer
			code := run(context.Background(), tc.args, &out, &errOut)
			if code != tc.code || !strings.Contains(errOut.String(), tc.errOut) {
				t.Fatalf("exit %d\nstdout %q\nstderr %q", code, out.String(), errOut.String())
			}
			if tc.code == 0 && (len(*seen) != 1 || (*seen)[0].Token != tc.token) {
				t.Fatalf("agent got %+v", *seen)
			}
			if tc.code != 0 && len(*seen) != 0 {
				t.Fatal("the agent ran")
			}
			for _, secret := range []string{"ctt_fromstdin", "ctk_secretkey", "ctt_a b", "ctt_second"} {
				if strings.Contains(out.String()+errOut.String(), secret) {
					t.Fatalf("output repeats %q:\n%s%s", secret, out.String(), errOut.String())
				}
			}
		})
	}
}

// TestNoSaveTokenFlag: enroll takes --no-save-token; run, configure and status do not.
func TestNoSaveTokenFlag(t *testing.T) {
	seen := stubAgents(t, strings.NewReader(""))
	config := filepath.Join(t.TempDir(), "config.json")
	var out, errOut bytes.Buffer
	if code := run(context.Background(), []string{"enroll", "CODE", "--no-save-token", "--config", config}, &out, &errOut); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	if len(*seen) != 1 || !(*seen)[0].NoSaveToken || (*seen)[0].Token != "" {
		t.Fatalf("agent got %+v", *seen)
	}
	for _, cmd := range []string{"run", "configure", "status"} {
		errOut.Reset()
		if code := run(context.Background(), []string{cmd, "--no-save-token"}, &out, &errOut); code != 2 ||
			!strings.Contains(errOut.String(), "flag provided but not defined: -no-save-token") {
			t.Errorf("%s --no-save-token: exit %d, stderr %q", cmd, code, errOut.String())
		}
	}
}

// TestTokenFlagsHelp: the usage text and each command's help name the token flags.
func TestTokenFlagsHelp(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want []string
	}{
		{[]string{"help"}, []string{"[--no-save-token]", "[--token-stdin | --token-fd N]", "ct-box-token: "}},
		{[]string{"run", "--help"}, []string{"Usage: " + synopsis["run"], "-token-stdin", "-token-fd"}},
		{[]string{"enroll", "--help"}, []string{"Usage: " + synopsis["enroll"], "-no-save-token", "-token-stdin", "-token-fd"}},
	} {
		var out bytes.Buffer
		if code := run(context.Background(), tc.args, &out, io.Discard); code != 0 {
			t.Fatalf("%q: exit %d", tc.args, code)
		}
		for _, w := range tc.want {
			if !strings.Contains(out.String(), w) {
				t.Errorf("%q lacks %q:\n%s", tc.args, w, out.String())
			}
		}
	}
	if !strings.Contains(synopsis["run"], "[--token-stdin | --token-fd N]") ||
		!strings.Contains(synopsis["enroll"], "[--no-save-token] [--token-stdin | --token-fd N]") {
		t.Errorf("synopsis %q", synopsis)
	}
}
