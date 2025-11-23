package cmd

import (
	"crate/internal/pkg"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// BuildCommand handles the build subcommand
func BuildCommand(args []string) error {
	fs := flag.NewFlagSet("build", flag.ExitOnError)
	var (
		inputDir       = fs.String("inputdir", "", "Input directory to package")
		binary         = fs.String("binary", "", "Single binary file to package")
		app            = fs.String("app", "", "macOS .app bundle to package (reads Info.plist for version and id)")
		output         = fs.String("output", "", "Output .pkg file path")
		identifier     = fs.String("id", "", "Package identifier (e.g., com.example.app). Auto-detected from Info.plist if --app is used")
		version        = fs.String("version", "1.0.0", "Package version. Auto-detected from Info.plist if --app is used")
		installLocation = fs.String("location", "", "Installation location (default: /Applications for --app, /usr/local/bin for --binary, /usr/local for --inputdir)")
		binaryPath     = fs.String("binary-path", "", "Install path for binary (relative to --location). Default: binary filename")
	)

	fs.Usage = func() {
		fmt.Fprintf(os.Stderr, "Usage: crate build [OPTIONS]\n\n")
		fmt.Fprintf(os.Stderr, "Options:\n")
		fs.PrintDefaults()
		fmt.Fprintf(os.Stderr, "\nExamples:\n")
		fmt.Fprintf(os.Stderr, "  # Package a macOS app bundle (auto-detects version and id from Info.plist):\n")
		fmt.Fprintf(os.Stderr, "  crate build --app ./MyApp.app --output MyApp.pkg\n\n")
		fmt.Fprintf(os.Stderr, "  # Package a directory:\n")
		fmt.Fprintf(os.Stderr, "  crate build --inputdir ./app --output app.pkg --id com.example.app\n\n")
		fmt.Fprintf(os.Stderr, "  # Package a single binary:\n")
		fmt.Fprintf(os.Stderr, "  crate build --binary ./myapp --output myapp.pkg --id com.example.myapp\n")
	}

	if err := fs.Parse(args); err != nil {
		return err
	}
	
	// Validate that exactly one input method is provided
	inputCount := 0
	if *inputDir != "" {
		inputCount++
	}
	if *binary != "" {
		inputCount++
	}
	if *app != "" {
		inputCount++
	}
	
	if inputCount == 0 {
		return fmt.Errorf("one of --app, --inputdir, or --binary is required")
	}
	if inputCount > 1 {
		return fmt.Errorf("cannot specify multiple input methods (use only one of --app, --inputdir, or --binary)")
	}
	if *output == "" {
		return fmt.Errorf("--output is required")
	}
	
	var inputAbs string
	var err error
	
	// Handle app bundle - extract metadata from Info.plist
	if *app != "" {
		appAbs, err := filepath.Abs(*app)
		if err != nil {
			return fmt.Errorf("invalid app path: %w", err)
		}
		
		info, err := os.Stat(appAbs)
		if err != nil {
			return fmt.Errorf("app bundle does not exist: %w", err)
		}
		if !info.IsDir() {
			return fmt.Errorf("--app must be a directory (a .app bundle), not a file")
		}
		
		// Parse Info.plist to get version and identifier
		appVersion, appID, err := pkg.ParseInfoPlist(appAbs)
		if err != nil {
			return fmt.Errorf("failed to parse Info.plist: %w", err)
		}
		
		// Use values from Info.plist if not explicitly provided
		if *identifier == "" {
			*identifier = appID
		}
		if *version == "1.0.0" || *version == "" {
			// Use version from Info.plist if not explicitly set
			*version = appVersion
		}
		
		// Default location to /Applications for app bundles
		if *installLocation == "" {
			*installLocation = "/Applications"
		}
		
		// Use app bundle as input directory
		inputAbs = appAbs
	}
	
	// Handle binary input
	if *binary != "" {
		// Default location to /usr/local/bin for binaries
		if *installLocation == "" {
			*installLocation = "/usr/local/bin"
		}
		binaryAbs, err := filepath.Abs(*binary)
		if err != nil {
			return fmt.Errorf("invalid binary path: %w", err)
		}

		// Check if binary exists and is a file
		info, err := os.Stat(binaryAbs)
		if err != nil {
			return fmt.Errorf("binary file does not exist: %w", err)
		}
		if info.IsDir() {
			return fmt.Errorf("--binary must be a file, not a directory (use --inputdir for directories)")
		}

		// Create temporary staging directory
		tmpStaging, err := os.MkdirTemp("", "crate-binary-*")
		if err != nil {
			return fmt.Errorf("failed to create staging directory: %w", err)
		}
		defer os.RemoveAll(tmpStaging)

		// Determine binary name
		binaryName := filepath.Base(binaryAbs)
		if *binaryPath != "" {
			binaryName = *binaryPath
		}

		// Parse install location to get directory structure
		// If install location is /usr/local/bin, we need bin/crate in staging
		// Build function will prepend /usr/local to everything in staging
		installDir := *installLocation
		
		// Extract the relative path from install location
		// /usr/local/bin -> bin
		// /usr/local -> (empty/root)
		// /tmp -> tmp
		var stagingPath string
		if installDir == "/" {
			stagingPath = binaryName
		} else {
			// Remove leading / and create relative path
			relPath := strings.TrimPrefix(installDir, "/")
			if relPath == "" {
				stagingPath = binaryName
			} else {
				stagingPath = filepath.Join(relPath, binaryName)
			}
			
			// Adjust install location to be the root parent
			// /usr/local/bin -> /usr/local
			// /usr/local -> /
			if installDir != "/" {
				parent := filepath.Dir(installDir)
				if parent == "/" {
					*installLocation = "/"
				} else {
					*installLocation = parent
				}
			}
		}

		// Create directory structure in staging area
		stagingBinary := filepath.Join(tmpStaging, stagingPath)
		stagingDir := filepath.Dir(stagingBinary)
		if err := os.MkdirAll(stagingDir, 0755); err != nil {
			return fmt.Errorf("failed to create staging directory: %w", err)
		}

		// Copy binary to staging area
		if err := copyFile(binaryAbs, stagingBinary); err != nil {
			return fmt.Errorf("failed to copy binary to staging: %w", err)
		}

		// Make binary executable
		if err := os.Chmod(stagingBinary, 0755); err != nil {
			return fmt.Errorf("failed to set binary permissions: %w", err)
		}

		// Use staging directory as input
		inputAbs = tmpStaging
	} else if *inputDir != "" {
		// Handle directory input
		// Default location to /usr/local for directories
		if *installLocation == "" {
			*installLocation = "/usr/local"
		}
		
		inputAbs, err = filepath.Abs(*inputDir)
		if err != nil {
			return fmt.Errorf("invalid input directory path: %w", err)
		}

		info, err := os.Stat(inputAbs)
		if err != nil {
			return fmt.Errorf("input directory does not exist: %w", err)
		}
		if !info.IsDir() {
			return fmt.Errorf("--inputdir must be a directory, not a file (use --binary for single files)")
		}
	}
	
	// Validate identifier is set (should be set by now, unless user explicitly wants to override)
	if *identifier == "" {
		return fmt.Errorf("--id is required (or use --app to auto-detect from Info.plist)")
	}

	outputAbs, err := filepath.Abs(*output)
	if err != nil {
		return fmt.Errorf("invalid output path: %w", err)
	}

	// Ensure output has .pkg extension
	if !strings.HasSuffix(outputAbs, ".pkg") {
		outputAbs += ".pkg"
	}

	config := pkg.BuildConfig{
		InputDir:        inputAbs,
		OutputPath:      outputAbs,
		Identifier:      *identifier,
		Version:         *version,
		InstallLocation: *installLocation,
	}

	fmt.Printf("Building package %s version %s...\n", *identifier, *version)
	if err := pkg.Build(config); err != nil {
		return fmt.Errorf("failed to build package: %w", err)
	}

	fmt.Printf("Package created successfully: %s\n", outputAbs)
	return nil
}

// copyFile copies a file from src to dst
func copyFile(src, dst string) error {
	srcFile, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("failed to open source file: %w", err)
	}
	defer srcFile.Close()

	// Ensure destination directory exists
	dstDir := filepath.Dir(dst)
	if err := os.MkdirAll(dstDir, 0755); err != nil {
		return fmt.Errorf("failed to create destination directory: %w", err)
	}

	dstFile, err := os.Create(dst)
	if err != nil {
		return fmt.Errorf("failed to create destination file: %w", err)
	}
	defer dstFile.Close()

	if _, err := io.Copy(dstFile, srcFile); err != nil {
		return fmt.Errorf("failed to copy file: %w", err)
	}

	// Copy file mode
	srcInfo, err := srcFile.Stat()
	if err == nil {
		if err := os.Chmod(dst, srcInfo.Mode()); err != nil {
			return fmt.Errorf("failed to set file mode: %w", err)
		}
	}

	return nil
}

