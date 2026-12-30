package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"strings"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/patchinstall"
)

// maybeRunCLI handles explicit CLI subcommands/flags while keeping zero-arg
// invocation dedicated to the stdio MCP server (Homebrew/client contract).
func maybeRunCLI(args []string, stdout, stderr io.Writer) (int, bool) {
	if len(args) == 0 {
		return 0, false
	}

	switch args[0] {
	case "--version", "-version", "-v", "version":
		_, _ = fmt.Fprintf(stdout, "ableton-osc-mcp %s (commit=%s, date=%s)\n", version, commit, date)
		return 0, true

	case "--help", "-h", "help":
		printCLIUsage(stdout)
		return 0, true

	case "install-patch":
		return runInstallPatch(args[1:], stdout, stderr), true

	default:
		_, _ = fmt.Fprintf(stderr, "unknown command or flag: %q\n\n", args[0])
		printCLIUsage(stderr)
		return 2, true
	}
}

func printCLIUsage(w io.Writer) {
	_, _ = fmt.Fprintln(w, "Usage:")
	_, _ = fmt.Fprintln(w, "  ableton-osc-mcp                                      Start stdio MCP server (default)")
	_, _ = fmt.Fprintln(w, "  ableton-osc-mcp install-patch [--target DIR] [--dry-run]")
	_, _ = fmt.Fprintln(w, "                                                       Install embedded AbletonOSC Remote Script patch")
	_, _ = fmt.Fprintln(w, "  ableton-osc-mcp --version | version                  Print build version information")
}

func runInstallPatch(args []string, stdout, stderr io.Writer) int {
	fsFlags := flag.NewFlagSet("install-patch", flag.ContinueOnError)
	fsFlags.SetOutput(stderr)
	target := fsFlags.String("target", "", "Path to AbletonOSC Remote Script directory (auto-detected if omitted)")
	dryRun := fsFlags.Bool("dry-run", false, "Preview changes without writing files")

	if err := fsFlags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fsFlags.NArg() > 0 {
		_, _ = fmt.Fprintf(stderr, "install-patch does not take positional arguments (use --target %s)\n", fsFlags.Arg(0))
		return 2
	}

	source, err := fs.Sub(remoteScriptFS, "remote-script/abletonosc")
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "internal error loading embedded remote-script: %v\n", err)
		return 1
	}

	res, err := patchinstall.Install(patchinstall.Options{
		Source: source,
		Target: *target,
		DryRun: *dryRun,
	})
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "install-patch failed: %v\n", err)
		return 1
	}

	prefix := ""
	verb := "Installed"
	if res.DryRun {
		prefix = "[dry-run] "
		verb = "Would install"
	}

	_, _ = fmt.Fprintf(stdout, "%sTarget AbletonOSC directory: %s\n", prefix, res.TargetDir)
	if len(res.FilesWritten) > 0 {
		_, _ = fmt.Fprintf(stdout, "%s%s %d handler file(s): %s\n", prefix, verb, len(res.FilesWritten), strings.Join(res.FilesWritten, ", "))
	}
	if len(res.FilesUnchanged) > 0 {
		_, _ = fmt.Fprintf(stdout, "%sUnchanged handler file(s) (%d): %s\n", prefix, len(res.FilesUnchanged), strings.Join(res.FilesUnchanged, ", "))
	}
	if res.InitPatched {
		_, _ = fmt.Fprintf(stdout, "%sabletonosc/__init__.py: updated imports\n", prefix)
	} else {
		_, _ = fmt.Fprintf(stdout, "%sabletonosc/__init__.py: already up to date\n", prefix)
	}
	if res.ManagerPatched {
		_, _ = fmt.Fprintf(stdout, "%smanager.py: registered modular patch handlers\n", prefix)
	} else {
		_, _ = fmt.Fprintf(stdout, "%smanager.py: already up to date\n", prefix)
	}

	if res.DryRun {
		_, _ = fmt.Fprintln(stdout, "[dry-run] No files were modified.")
	} else {
		_, _ = fmt.Fprintln(stdout, "Done. Fully restart Ableton Live for changes to take effect.")
	}
	return 0
}
