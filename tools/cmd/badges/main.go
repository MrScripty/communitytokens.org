// Command badges composes the 88×31 badge images in web/img/badges from the badge manifest
// (internal/badges/badges.json), the icon masters (web/img/icons), the palette in web/style.css
// and the Pixelify Sans font in web/fonts. Each badge is written at 1x, with @2x and @4x copies
// scaled by nearest neighbour. The output is the same bytes on every run, and
// TestComposeDeterministic holds the committed files to it.
//
// Run it from tools/ after changing any of those inputs:
//
//	go run ./cmd/badges
//
// -root names the repository root; the default is the directory above tools/.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run composes the badges under -root and writes them there; it returns the exit code.
func run(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("badges", flag.ContinueOnError)
	flags.SetOutput(stderr)
	root := flags.String("root", "..", "the repository root")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if err := write(*root, stdout); err != nil {
		_, _ = fmt.Fprintf(stderr, "badges: %v\n", err) // the exit code reports the failure if stderr cannot
		return 1
	}
	return 0
}

func write(root string, stdout io.Writer) (err error) {
	dir, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, dir.Close()) }()
	files, err := compose(dir.FS())
	if err != nil {
		return err
	}
	if err := dir.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		if err := dir.WriteFile(name, files[name], 0o644); err != nil {
			return err
		}
	}
	_, err = fmt.Fprintf(stdout, "badges: wrote %d files in %s\n", len(files), outDir)
	return err
}
