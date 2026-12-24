package main

import (
	"crate/internal/cmd"
	"crate/internal/pkg"
	"flag"
	"fmt"
	"os"
)

var (
	version = "0.1.0"
	name    = "crate"
)

func main() {
	var (
		showVersion bool
		help        bool
		trace       bool
	)

	flag.BoolVar(&showVersion, "version", false, "Show version information")
	flag.BoolVar(&showVersion, "v", false, "Show version information (shorthand)")
	flag.BoolVar(&help, "help", false, "Show help information")
	flag.BoolVar(&help, "h", false, "Show help information (shorthand)")
	flag.BoolVar(&trace, "trace", false, "Print fetches, archive opens and build steps")

	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "Usage: %s [OPTIONS] COMMAND [ARGS...]\n\n", name)
		fmt.Fprintf(os.Stderr, "Commands:\n")
		fmt.Fprintf(os.Stderr, "  build    Build a macOS .pkg installer file\n")
		fmt.Fprintf(os.Stderr, "  ls       List files in a disk image, .xip or .aea archive\n")
		fmt.Fprintf(os.Stderr, "  extract  Extract a path from a disk image, .xip or .aea archive\n")
		fmt.Fprintf(os.Stderr, "  version  Print CFBundleShortVersionString from an app, disk image, .xip or .aea\n")
		fmt.Fprintf(os.Stderr, "  verify   Check that a disk image, .xip or .aea archive is fully readable\n")
		fmt.Fprintf(os.Stderr, "\nOptions:\n")
		flag.PrintDefaults()
		fmt.Fprintf(os.Stderr, "\nExamples:\n")
		fmt.Fprintf(os.Stderr, "  %s build --inputdir ./app --output app.pkg --id com.example.app\n", name)
		fmt.Fprintf(os.Stderr, "  %s build --binary ./myapp --output myapp.pkg --id com.example.myapp\n", name)
		fmt.Fprintf(os.Stderr, "  %s --version\n", name)
		fmt.Fprintf(os.Stderr, "  %s -trace build --app https://example.com/App.dmg\n", name)
	}

	flag.Parse()
	if trace {
		pkg.SetTrace(true)
	}

	if showVersion {
		fmt.Printf("%s version %s\n", name, version)
		os.Exit(0)
	}

	if help {
		flag.Usage()
		os.Exit(0)
	}

	if flag.NArg() == 0 {
		flag.Usage()
		os.Exit(1)
	}

	command := flag.Arg(0)
	args := flag.Args()[1:]

	switch command {
	case "build":
		if err := cmd.BuildCommand(args); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
	case "ls":
		if err := cmd.ListCommand(args); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
	case "extract":
		if err := cmd.ExtractCommand(args); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
	case "version":
		if err := cmd.VersionCommand(args); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
	case "verify":
		if err := cmd.VerifyCommand(args); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
	default:
		fmt.Fprintf(os.Stderr, "Unknown command: %s\n", command)
		fmt.Fprintf(os.Stderr, "Use --help for usage information.\n")
		os.Exit(1)
	}
}
