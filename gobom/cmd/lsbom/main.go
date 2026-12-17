package main

import (
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/virtualpeter/gobom"
)

func main() {
	var (
		pathsOnly = flag.Bool("s", false, "Print pathnames only")
		listFiles = flag.Bool("f", false, "List files")
		listDirs  = flag.Bool("d", false, "List directories")
		listLinks = flag.Bool("l", false, "List symbolic links")
		params    = flag.String("p", "", "Print specific parameters (f=filename, m=mode, u=uid, g=gid, s=size, c=checksum, etc.)")
		help      = flag.Bool("h", false, "Show help")
	)

	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "Usage: %s [options] bom-file ...\n\n", os.Args[0])
		fmt.Fprintf(os.Stderr, "Options:\n")
		flag.PrintDefaults()
		fmt.Fprintf(os.Stderr, "\nParameter codes for -p:\n")
		fmt.Fprintf(os.Stderr, "  f    file name\n")
		fmt.Fprintf(os.Stderr, "  m    file mode (permissions)\n")
		fmt.Fprintf(os.Stderr, "  u    user id\n")
		fmt.Fprintf(os.Stderr, "  g    group id\n")
		fmt.Fprintf(os.Stderr, "  s    file size\n")
		fmt.Fprintf(os.Stderr, "  c    32-bit checksum\n")
		fmt.Fprintf(os.Stderr, "  /    user id/group id\n")
		fmt.Fprintf(os.Stderr, "  t    mod time\n")
		fmt.Fprintf(os.Stderr, "  l    link name\n")
		fmt.Fprintf(os.Stderr, "\nExamples:\n")
		fmt.Fprintf(os.Stderr, "  %s bom-file\n", os.Args[0])
		fmt.Fprintf(os.Stderr, "  %s -s bom-file\n", os.Args[0])
		fmt.Fprintf(os.Stderr, "  %s -p fm/scl bom-file\n", os.Args[0])
	}

	flag.Parse()

	if *help {
		flag.Usage()
		os.Exit(0)
	}

	args := flag.Args()
	if len(args) == 0 {
		fmt.Fprintf(os.Stderr, "Error: at least one BOM file is required\n\n")
		flag.Usage()
		os.Exit(1)
	}

	// Determine what to list
	listType := 0
	if *listFiles {
		listType |= 1
	}
	if *listDirs {
		listType |= 2
	}
	if *listLinks {
		listType |= 4
	}
	if listType == 0 {
		listType = 7 // List all by default
	}

	// Default parameters if not specified
	paramStr := *params
	if paramStr == "" {
		paramStr = "fm/scl"
	}

	// Process each BOM file
	for _, bomPath := range args {
		if err := listBOM(bomPath, *pathsOnly, listType, paramStr); err != nil {
			fmt.Fprintf(os.Stderr, "Error reading %s: %v\n", bomPath, err)
			os.Exit(1)
		}
	}
}

func listBOM(bomPath string, pathsOnly bool, listType int, params string) error {
	entries, err := gobom.ReadBOM(bomPath)
	if err != nil {
		return err
	}

	for _, entry := range entries {
		// Filter by type
		if listType&1 == 0 && entry.Type == gobom.TypeFile {
			continue
		}
		if listType&2 == 0 && entry.Type == gobom.TypeDir {
			continue
		}
		if listType&4 == 0 && entry.Type == gobom.TypeLink {
			continue
		}

		if pathsOnly {
			// Strip "./" prefix for display (matches macOS lsbom behavior)
			displayPath := entry.Path
			if strings.HasPrefix(displayPath, "./") {
				displayPath = displayPath[2:]
			}
			fmt.Println(displayPath)
			continue
		}

		// Print according to parameters
		var parts []string
		for _, p := range params {
			switch p {
			case 'f':
				// Strip "./" prefix for display (matches macOS lsbom behavior)
				displayPath := entry.Path
				if strings.HasPrefix(displayPath, "./") {
					displayPath = displayPath[2:]
				}
				parts = append(parts, displayPath)
			case 'm':
				parts = append(parts, fmt.Sprintf("%o", entry.Mode))
			case 'u':
				parts = append(parts, fmt.Sprintf("%d", entry.UID))
			case 'g':
				parts = append(parts, fmt.Sprintf("%d", entry.GID))
			case '/':
				parts = append(parts, fmt.Sprintf("%d/%d", entry.UID, entry.GID))
			case 's':
				if entry.Type == gobom.TypeFile || entry.Type == gobom.TypeLink {
					parts = append(parts, fmt.Sprintf("%d", entry.Size))
				}
			case 'c':
				if entry.Type == gobom.TypeFile || entry.Type == gobom.TypeLink {
					parts = append(parts, fmt.Sprintf("%d", entry.Checksum))
				}
			case 't':
				parts = append(parts, fmt.Sprintf("%d", entry.ModTime))
			case 'l':
				if entry.Type == gobom.TypeLink {
					parts = append(parts, entry.LinkName)
				}
			}
		}

		if len(parts) > 0 {
			fmt.Println(strings.Join(parts, "\t"))
		} else {
			// Default format: path mode uid/gid [size checksum] [linkname]
			// Strip "./" prefix for display (matches macOS lsbom behavior)
			displayPath := entry.Path
			if strings.HasPrefix(displayPath, "./") {
				displayPath = displayPath[2:]
			}
			line := fmt.Sprintf("%s\t%o\t%d/%d", displayPath, entry.Mode, entry.UID, entry.GID)
			if entry.Type == gobom.TypeFile || entry.Type == gobom.TypeLink {
				line += fmt.Sprintf("\t%d\t%d", entry.Size, entry.Checksum)
				if entry.Type == gobom.TypeLink && entry.LinkName != "" {
					line += "\t" + entry.LinkName
				}
			}
			fmt.Println(line)
		}
	}

	return nil
}
