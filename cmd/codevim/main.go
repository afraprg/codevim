// Command codevim is a minimal terminal code editor.
package main

import (
	"errors"
	"fmt"
	"os"
	"runtime"

	"codevim/internal/app"
	"codevim/internal/config"
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(argv []string) int {
	cwd, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, "codevim:", err)
		return 1
	}
	args, err := parseArgs(argv, cwd, os.Stat)
	if err != nil {
		fmt.Fprintln(os.Stderr, "codevim:", err)
		return 2
	}
	if args.help {
		fmt.Printf(usage, config.Dir())
		return 0
	}
	if args.version {
		fmt.Printf("codevim %s (%s, %s/%s)\n", app.Version, runtime.Version(), runtime.GOOS, runtime.GOARCH)
		return 0
	}
	if args.keys {
		return runKeys()
	}
	for _, w := range args.warnings {
		fmt.Fprintln(os.Stderr, "codevim:", w)
	}
	a, err := app.New(app.Options{Root: args.root, Files: args.files, NoSession: args.noSession})
	if err != nil {
		fmt.Fprintln(os.Stderr, "codevim:", err)
		return 1
	}
	if err := a.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "codevim: crashed; unsaved files were written as *.codevim-recovered")
		var crash *app.CrashError
		if errors.As(err, &crash) && crash.Log != "" {
			fmt.Fprintln(os.Stderr, "codevim: the report is in", crash.Log)
		}
		fmt.Fprintln(os.Stderr, err)
		return 3
	}
	return 0
}
