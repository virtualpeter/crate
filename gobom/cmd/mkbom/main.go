package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/virtualpeter/gobom"
)

func main() {
	var (
		uid       = flag.Uint("u", 0, "Force user ID (default: 0)")
		gid       = flag.Uint("g", 0, "Force group ID (default: 0)")
		inputFile = flag.Bool("i", false, "Treat source as a file in lsbom format")
		help      = flag.Bool("h", false, "Show help")
	)

	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "Usage: %s [options] source target-bom-file\n\n", os.Args[0])
		fmt.Fprintf(os.Stderr, "Options:\n")
		flag.PrintDefaults()
		fmt.Fprintf(os.Stderr, "\nExamples:\n")
		fmt.Fprintf(os.Stderr, "  %s /path/to/directory output.bom\n", os.Args[0])
		fmt.Fprintf(os.Stderr, "  %s -u 0 -g 80 /path/to/directory output.bom\n", os.Args[0])
		fmt.Fprintf(os.Stderr, "  %s -i filelist.txt output.bom\n", os.Args[0])
	}

	flag.Parse()

	if *help {
		flag.Usage()
		os.Exit(0)
	}

	args := flag.Args()
	if len(args) != 2 {
		fmt.Fprintf(os.Stderr, "Error: source and target-bom-file are required\n\n")
		flag.Usage()
		os.Exit(1)
	}

	source := args[0]
	target := args[1]

	// Check if source exists
	if _, err := os.Stat(source); os.IsNotExist(err) {
		fmt.Fprintf(os.Stderr, "Error: source path does not exist: %s\n", source)
		os.Exit(1)
	}

	// If -i flag is set, source should be a file list
	if *inputFile {
		fmt.Fprintf(os.Stderr, "Error: -i flag (file list input) is not yet supported\n")
		fmt.Fprintf(os.Stderr, "Please use directory input instead\n")
		os.Exit(1)
	}

	// Check if source is a directory
	sourceInfo, err := os.Stat(source)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: failed to stat source: %v\n", err)
		os.Exit(1)
	}

	if !sourceInfo.IsDir() {
		fmt.Fprintf(os.Stderr, "Error: source must be a directory\n")
		os.Exit(1)
	}

	// Ensure target directory exists
	targetDir := filepath.Dir(target)
	if targetDir != "." && targetDir != "" {
		if err := os.MkdirAll(targetDir, 0755); err != nil {
			fmt.Fprintf(os.Stderr, "Error: failed to create target directory: %v\n", err)
			os.Exit(1)
		}
	}

	// Generate BOM
	if err := gobom.Generate(source, target); err != nil {
		fmt.Fprintf(os.Stderr, "Error: failed to create BOM: %v\n", err)
		os.Exit(1)
	}

	// Note: uid and gid flags are accepted for compatibility but not yet implemented
	// The current implementation always uses 0/0 (root/wheel)
	if *uid != 0 || *gid != 0 {
		fmt.Fprintf(os.Stderr, "Warning: -u and -g flags are accepted but not yet implemented\n")
		fmt.Fprintf(os.Stderr, "All entries will have UID/GID set to 0/0\n")
	}

	fmt.Printf("BOM file created: %s\n", target)
}
