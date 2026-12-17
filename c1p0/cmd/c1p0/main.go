package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/virtualpeter/c1p0"
)

func main() {
	var (
		// cpio-compatible flags
		create   = flag.Bool("o", false, "Create archive (copy-out mode)")
		format   = flag.String("format", "newc", "Archive format (only 'newc' supported)")
		output   = flag.String("F", "", "Output archive file")
		outputAlt = flag.String("O", "", "Output archive file (alternative)")
		verbose  = flag.Bool("v", false, "Verbose output")
		verboseLong = flag.Bool("verbose", false, "Verbose output (long form)")
		
		// Legacy flags for backward compatibility
		inputDir = flag.String("input", "", "Input directory to package into CPIO archive (legacy)")
		outputLegacy = flag.String("output", "", "Output .cpio file path (legacy)")
		
		// Standard flags
		help    = flag.Bool("help", false, "Show help message")
		version = flag.Bool("version", false, "Show version")
	)

	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "c1p0 - Create CPIO archives in newc format\n\n")
		fmt.Fprintf(os.Stderr, "Usage: c1p0 -o [OPTIONS] [DIRECTORY] > [archive]\n")
		fmt.Fprintf(os.Stderr, "   or: c1p0 -o -F archive.cpio [DIRECTORY]\n")
		fmt.Fprintf(os.Stderr, "   or: c1p0 --input DIR --output archive.cpio (legacy)\n\n")
		fmt.Fprintf(os.Stderr, "Options:\n")
		flag.PrintDefaults()
		fmt.Fprintf(os.Stderr, "\nExamples:\n")
		fmt.Fprintf(os.Stderr, "  c1p0 -o -F archive.cpio ./directory\n")
		fmt.Fprintf(os.Stderr, "  c1p0 -o --format=newc -F archive.cpio ./directory\n")
		fmt.Fprintf(os.Stderr, "  c1p0 --input ./directory --output archive.cpio  (legacy)\n")
		fmt.Fprintf(os.Stderr, "\n")
		fmt.Fprintf(os.Stderr, "c1p0 creates CPIO archives in the newc format used by macOS .pkg files.\n")
		fmt.Fprintf(os.Stderr, "The archive will include all files and directories from the input directory.\n")
		fmt.Fprintf(os.Stderr, "\n")
		fmt.Fprintf(os.Stderr, "Note: c1p0 is compatible with cpio command-line arguments.\n")
		fmt.Fprintf(os.Stderr, "Only create mode (-o) is currently supported.\n")
	}

	flag.Parse()

	if *help {
		flag.Usage()
		os.Exit(0)
	}

	if *version {
		fmt.Println("c1p0 version 0.1.0")
		os.Exit(0)
	}

	// Determine input directory
	var inputDirectory string
	if *inputDir != "" {
		// Legacy mode
		inputDirectory = *inputDir
	} else if flag.NArg() > 0 {
		// Positional argument
		inputDirectory = flag.Arg(0)
	} else {
		fmt.Fprintf(os.Stderr, "Error: input directory is required (use positional argument or --input)\n\n")
		flag.Usage()
		os.Exit(1)
	}

	// Determine output file
	var outputFile string
	if *output != "" {
		outputFile = *output
	} else if *outputAlt != "" {
		outputFile = *outputAlt
	} else if *outputLegacy != "" {
		outputFile = *outputLegacy
	} else {
		// If no output specified, check if we're in create mode and should write to stdout
		// For now, require explicit output file
		fmt.Fprintf(os.Stderr, "Error: output file is required (use -F, -O, or --output)\n\n")
		flag.Usage()
		os.Exit(1)
	}

	// Validate format (only newc is supported)
	if *format != "newc" {
		fmt.Fprintf(os.Stderr, "Error: only 'newc' format is supported, got: %s\n", *format)
		os.Exit(1)
	}

	// For cpio compatibility, -o flag should be present for create mode
	// Legacy mode (--input/--output) doesn't require -o for backward compatibility
	createMode := *create
	if !createMode && *inputDir == "" && *outputLegacy == "" {
		// If using new-style args without legacy flags, require -o
		fmt.Fprintf(os.Stderr, "Error: -o (create mode) is required\n\n")
		flag.Usage()
		os.Exit(1)
	}

	// Check if input directory exists
	absInputDir, err := filepath.Abs(inputDirectory)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: failed to resolve input directory: %v\n", err)
		os.Exit(1)
	}

	info, err := os.Stat(absInputDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: input directory does not exist: %v\n", err)
		os.Exit(1)
	}
	if !info.IsDir() {
		fmt.Fprintf(os.Stderr, "Error: input path is not a directory: %s\n", absInputDir)
		os.Exit(1)
	}

	// Verbose output
	verbosity := *verbose || *verboseLong

	// Create CPIO archive
	outFile, err := os.Create(outputFile)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: failed to create output file: %v\n", err)
		os.Exit(1)
	}
	defer outFile.Close()

	if verbosity {
		// cpio -v outputs each file name as it's processed
		// Walk directory and output file names
		filepath.Walk(absInputDir, func(path string, info os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			relPath, err := filepath.Rel(absInputDir, path)
			if err != nil {
				return err
			}
			if relPath == "." {
				return nil
			}
			// Output in cpio-style format
			fmt.Fprintf(os.Stderr, "%s\n", filepath.ToSlash(relPath))
			return nil
		})
	}
	
	if err := c1p0.CreateArchive(absInputDir, outFile); err != nil {
		fmt.Fprintf(os.Stderr, "Error: failed to create CPIO archive: %v\n", err)
		os.Exit(1)
	}
}

