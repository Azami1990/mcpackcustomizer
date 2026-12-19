// Command mcpackcustomizer applies a profile of extra mods and config
// changes to a Minecraft modpack instance or server.
package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"mcpackcustomizer/internal/profile"
	"mcpackcustomizer/internal/runner"
	"mcpackcustomizer/internal/webui"
)

var version = "dev"

func main() {
	os.Exit(run())
}

func run() int {
	var opt runner.Options
	var gui, cli, noBrowser, showVersion bool
	flag.StringVar(&opt.ProfilePath, "profile", "", "profile JSON file (default: profile.json or the only .json file next to the program)")
	flag.StringVar(&opt.InstancePath, "path", "", "instance or server folder (asked if not given)")
	flag.StringVar(&opt.Mode, "mode", "", "\"new\" for a new setup (also applies world settings) or \"update\" (asked if not given)")
	flag.StringVar(&opt.Side, "side", "", "\"client\" or \"server\" (detected if not given)")
	flag.BoolVar(&opt.Yes, "yes", false, "answer every question with its default, without asking")
	flag.BoolVar(&opt.DryRun, "dry-run", false, "only show what would change, write nothing")
	flag.BoolVar(&opt.Reconfigure, "reconfigure", false, "ask the optional questions again instead of using saved answers")
	flag.BoolVar(&gui, "gui", false, "open the page in the web browser; -profile, -path, -mode and -side preselect it (default when started without options on a desktop)")
	flag.BoolVar(&cli, "cli", false, "ask on the console, never open the page")
	flag.BoolVar(&noBrowser, "no-browser", false, "with -gui: only print the address of the page")
	flag.BoolVar(&showVersion, "version", false, "print the version and exit")
	flag.Usage = func() {
		out := flag.CommandLine.Output()
		fmt.Fprintf(out, "MC Pack Customizer %s\n\nApplies extra mods and config changes from a profile to a Minecraft instance or server.\n\nUsage:\n  mcpackcustomizer [options]\n\nOptions:\n", version)
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() > 0 {
		// flag stops at the first non-flag argument, so anything after it
		// (even -dry-run) would be ignored silently.
		fmt.Fprintf(os.Stderr, "unexpected argument %q (put paths with spaces in quotes and use -path)\n\n", flag.Arg(0))
		flag.Usage()
		return 2
	}
	if showVersion {
		fmt.Println(version)
		return 0
	}
	switch opt.Side {
	case "", profile.SideClient, profile.SideServer:
	default:
		fmt.Fprintf(os.Stderr, "unknown side %q (use client or server)\n", opt.Side)
		return 2
	}

	switch opt.Mode {
	case "", runner.ModeNew, runner.ModeUpdate:
	default:
		fmt.Fprintf(os.Stderr, "unknown mode %q (use new or update)\n", opt.Mode)
		return 2
	}
	switch {
	case gui && cli:
		fmt.Fprintln(os.Stderr, "use either -gui or -cli")
		return 2
	case gui && (opt.Yes || opt.DryRun || opt.Reconfigure):
		fmt.Fprintln(os.Stderr, "-yes, -dry-run and -reconfigure do not work with -gui, choose on the page instead")
		return 2
	case noBrowser && !gui:
		fmt.Fprintln(os.Stderr, "-no-browser only works with -gui")
		return 2
	}

	// Started without arguments, e.g. by double-click.
	bare := len(os.Args) == 1
	if gui || (bare && webui.HasDesktop() && !inputRedirected()) {
		err := webui.Serve(webui.Config{Version: version, Defaults: opt, OpenBrowser: !noBrowser, Out: os.Stdout})
		if err == nil {
			return 0
		}
		fmt.Fprintln(os.Stderr, "Error: cannot show the page:", err)
		if gui {
			return 1
		}
	}

	code := 0
	if opt.ProfilePath == "" {
		p, err := findProfile()
		if err != nil {
			fmt.Fprintln(os.Stderr, "Error:", err)
			code = 2
		}
		opt.ProfilePath = p
	}
	if code == 0 {
		if err := runner.Run(opt); err != nil {
			if !errors.Is(err, runner.ErrHadErrors) {
				fmt.Fprintln(os.Stderr, "\nError:", err)
			}
			code = 1
		}
	}
	if bare || (cli && flag.NFlag() == 1) { // keep the window open so the summary can be read
		fmt.Print("\nPress Enter to close...")
		bufio.NewReader(os.Stdin).ReadString('\n')
	}
	return code
}

// findProfile looks for profile.json, or else a single other .json file,
// next to the program and then in the current folder.
func findProfile() (string, error) {
	var dirs []string
	if exe, err := os.Executable(); err == nil {
		dirs = append(dirs, filepath.Dir(exe))
	}
	if wd, err := os.Getwd(); err == nil {
		dirs = append(dirs, wd)
	}
	for _, dir := range dirs {
		if p := filepath.Join(dir, "profile.json"); fileExists(p) {
			return p, nil
		}
		matches, _ := filepath.Glob(filepath.Join(dir, "*.json"))
		var candidates []string
		for _, m := range matches {
			if !strings.EqualFold(filepath.Base(m), "answers.json") {
				candidates = append(candidates, m)
			}
		}
		if len(candidates) == 1 {
			return candidates[0], nil
		}
		if len(candidates) > 1 {
			return "", fmt.Errorf("several profiles in %s, choose one with --profile or name it profile.json", dir)
		}
	}
	return "", errors.New("no profile found: put profile.json next to the program or use --profile")
}

// inputRedirected reports whether answers come from a file or a pipe.
func inputRedirected() bool {
	info, err := os.Stdin.Stat()
	return err == nil && (info.Mode().IsRegular() || info.Mode()&os.ModeNamedPipe != 0)
}

func fileExists(p string) bool {
	info, err := os.Stat(p)
	return err == nil && !info.IsDir()
}
