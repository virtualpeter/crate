package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/virtualpeter/xardoz"
)

func main() {
	var (
		inputDir  = flag.String("input", "", "Input directory containing files to package into XAR archive")
		output    = flag.String("output", "", "Output .xar or .pkg file path")
		help      = flag.Bool("help", false, "Show help message")
		version   = flag.Bool("version", false, "Show version")
	)

	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "xardoz - Create XAR archives\n\n")
		fmt.Fprintf(os.Stderr, "Usage: xardoz [OPTIONS]\n\n")
		fmt.Fprintf(os.Stderr, "Options:\n")
		flag.PrintDefaults()
		fmt.Fprintf(os.Stderr, "\nExample:\n")
		fmt.Fprintf(os.Stderr, "  xardoz --input ./package-contents --output package.pkg\n")
		fmt.Fprintf(os.Stderr, "\n")
		fmt.Fprintf(os.Stderr, "xardoz creates XAR archives compatible with macOS .pkg files.\n")
		fmt.Fprintf(os.Stderr, "The input directory should contain Bom, PackageInfo, and Payload files.\n")
	}

	flag.Parse()

	if *help {
		flag.Usage()
		os.Exit(0)
	}

	if *version {
		fmt.Println("xardoz version 0.1.0")
		os.Exit(0)
	}

	if *inputDir == "" {
		fmt.Fprintf(os.Stderr, "Error: --input is required\n\n")
		flag.Usage()
		os.Exit(1)
	}

	if *output == "" {
		fmt.Fprintf(os.Stderr, "Error: --output is required\n\n")
		flag.Usage()
		os.Exit(1)
	}

	// Create XAR archive
	fmt.Printf("Creating XAR archive from %s...\n", *inputDir)
	if err := xardoz.Create(*inputDir, *output); err != nil {
		fmt.Fprintf(os.Stderr, "Error: failed to create XAR archive: %v\n", err)
		os.Exit(1)
	}

	fmt.Printf("XAR archive created successfully: %s\n", *output)
}

