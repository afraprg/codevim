// Command codevim is a minimal terminal code editor.
package main

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"runtime/pprof"

	"codevim/internal/app"
	"codevim/internal/config"
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(argv []string) int {
	defer profile()()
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
	err = a.Run()
	if err != nil {
		fmt.Fprintln(os.Stderr, "codevim: crashed")
	}
	for _, r := range a.Recovered() {
		fmt.Fprintf(os.Stderr, "codevim: unsaved changes to %s were kept in %s\n", r.Original, r.Copy)
	}
	if err != nil {
		var crash *app.CrashError
		if errors.As(err, &crash) && crash.Log != "" {
			fmt.Fprintln(os.Stderr, "codevim: the report is in", crash.Log)
		}
		fmt.Fprintln(os.Stderr, err)
		return 3
	}
	return 0
}

// profile writes Go profiles when the environment asks for them:
// CODEVIM_CPUPROFILE for the CPU while CodeVim runs, CODEVIM_MEMPROFILE for
// the heap when it exits. They are for developers (go tool pprof).
func profile() (stop func()) {
	var stops []func()
	if path := os.Getenv("CODEVIM_CPUPROFILE"); path != "" {
		if f, err := os.Create(path); err == nil && pprof.StartCPUProfile(f) == nil {
			stops = append(stops, func() { pprof.StopCPUProfile(); f.Close() })
		}
	}
	if path := os.Getenv("CODEVIM_MEMPROFILE"); path != "" {
		stops = append(stops, func() {
			if f, err := os.Create(path); err == nil {
				runtime.GC()
				_ = pprof.WriteHeapProfile(f)
				f.Close()
			}
		})
	}
	return func() {
		for _, s := range stops {
			s()
		}
	}
}
