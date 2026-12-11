package main

import (
	"reflect"
	"strings"
	"testing"

	"mvdan.cc/sh/v3/syntax"
)

func wordsOf(t *testing.T, src string) []*syntax.Word {
	t.Helper()
	f, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(src), "")
	if err != nil {
		t.Fatal(err)
	}
	call, ok := f.Stmts[0].Cmd.(*syntax.CallExpr)
	if !ok {
		t.Fatalf("%q is not a simple command", src)
	}
	return call.Args
}

// TestFieldsW2 pins the evaluator: quotes, escapes, $'...', braces with
// quoted alternatives, globs, substitutions and the variables it answers.
func TestFieldsW2(t *testing.T) {
	c := &checker{env: corpusWorld().env(), st: state{dir: "/fx/feat", dirOK: true, cur: map[string]curEntry{}}}
	static := map[string][]string{
		`x {"main",}`:                 {"main"},
		`x {main,}`:                   {"main"},
		`x {'--no-verify',-q}`:        {"--no-verify", "-q"},
		`x a{,}b`:                     {"ab", "ab"},
		`x {,}`:                       nil,
		`x {"",}`:                     {""},
		`x $'\x6dain'`:                {"main"},
		`x ma\in "a"'b'`:              {"main", "ab"},
		`x {owner}`:                   {"{owner}"},
		`x HEAD@{1}`:                  {"HEAD@{1}"},
		`x {1..3}`:                    {"1", "2", "3"},
		`x ~/a "$HOME"`:               {"/fx/home/a", "/fx/home"},
		`x "$PWD/y"`:                  {"/fx/feat/y"},
		`x $((1+2))`:                  {"3"},
		"x \"$(cat <<'E'\nhi\nE\n)\"": {"hi"},
	}
	for src, want := range static {
		var got []string
		for _, w := range wordsOf(t, src)[1:] {
			vals, ok := c.staticFields(w)
			if !ok {
				t.Errorf("%s: %s should be static", src, wordSource(w))
			}
			got = append(got, vals...)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: fields %q, want %q", src, got, want)
		}
	}
	dynamic := []struct {
		src            string
		prefix, suffix string
		split          bool
	}{
		{`x "$B"`, "", "", false},
		{`x $B`, "", "", true},
		{`x -m"$MSG"`, "-m", "", false},
		{`x --message="$(date)"`, "--message=", "", false},
		{`x src/"$F".go`, "src/", ".go", false},
		{`x "$(git --exec-path)/git-push"`, "", "/git-push", false},
		{`x $(git --exec-path)/git-push`, "", "/git-push", true},
		{`x ma*`, "ma", "", true},
		{`x <(echo)`, "", "", true},
		{`x {a,b}$X`, "", "", true},
		// Round-4 ruling: array expansions give several words even quoted.
		{`x "${x[@]}"`, "", "", true},
		{`x "$@"`, "", "", true},
		{`x -m"${@:2}"`, "-m", "", true},
		{`x "${!x[@]}"`, "", "", true},
		{`x "${!pre@}"`, "", "", true},
		{`x "${!name}"`, "", "", true},
		{`x "${!pre*}"`, "", "", false},
		{`x "${x:-$@}"`, "", "", true},
		{`x "${x[*]}"`, "", "", false},
		{`x "$*"`, "", "", false},
		{`x "${#x[@]}"`, "", "", false},
		{`x "$(echo "$@")"`, "", "", false},
		{`x ~other/y`, "", "/y", false},
	}
	for _, d := range dynamic {
		w := wordsOf(t, d.src)[1]
		if _, ok := c.staticFields(w); ok {
			t.Errorf("%s should be dynamic", d.src)
			continue
		}
		f := c.dynamicField(w)
		if f.prefix != d.prefix || f.suffix != d.suffix || f.split != d.split {
			t.Errorf("%s: prefix %q suffix %q split %v, want %q %q %v", d.src, f.prefix, f.suffix, f.split, d.prefix, d.suffix, d.split)
		}
	}
	// With the directory unknown, $PWD is not known either.
	c.st.dirOK = false
	if _, ok := c.staticFields(wordsOf(t, `x "$PWD"`)[1]); ok {
		t.Error("$PWD with an unknown directory should be dynamic")
	}
}
