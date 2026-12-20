package cmd

import (
	"crate/internal/pkg"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// BuildCommand handles the build subcommand
func BuildCommand(args []string) error {
	fs := flag.NewFlagSet("build", flag.ExitOnError)
	var (
		inputDir        = fs.String("inputdir", "", "Directory whose contents are installed at --location")
		binary          = fs.String("binary", "", "Single binary file to package")
		app             = fs.String("app", "", "macOS bundle installed by name inside --location (reads Info.plist for version and id)")
		output          = fs.String("output", "", "Output .pkg file path")
		identifier      = fs.String("id", "", "Package identifier (e.g., com.example.app). Defaults to CFBundleIdentifier with --app")
		version         = fs.String("version", "1.0.0", "Package version. Defaults to CFBundleShortVersionString with --app")
		installLocation = fs.String("location", "", "Installation location (default: /Applications for --app, /usr/local/bin for --binary, /usr/local for --inputdir)")
		binaryPath      = fs.String("binary-path", "", "Install path for binary (relative to --location). Default: binary filename")
		scripts         = fs.String("scripts", "", "Directory of install scripts and helper files, like pkgbuild --scripts")
		noXattrs        = fs.Bool("no-xattrs", false, "Omit AppleDouble extended-attribute sidecars")
		compression     = fs.String("compression", "legacy", "Payload compression: legacy or gzip (default), pbzx, or latest (pbzx unless --min-os-version is before 10.10)")
		minOSVersion    = fs.String("min-os-version", "", "Minimum macOS version recorded in PackageInfo (12.0 with pbzx when unset)")
		postinstall     = fs.String("postinstall-action", "none", "Action after installation: none, logout, restart or shutdown")
		auth            = fs.String("auth", "root", "Authorization Installer requires: root or none")
		overwritePerms  = fs.Bool("overwrite-permissions", true, "Replace the permissions of existing files and directories with the payload's")
		relocatable     = fs.Bool("relocatable", false, "Update top-level bundles where the user has moved them (BundleIsRelocatable)")
		versionChecked  = fs.Bool("version-checked", true, "Skip a top-level bundle when a newer version is installed (BundleIsVersionChecked)")
		bundleOverwrite = fs.String("bundle-overwrite", "upgrade", "Existing top-level bundles: upgrade (replace), update (overwrite, keep extra files) or none (BundleOverwriteAction)")
		strictID        = fs.Bool("strict-identifier", true, "Only replace an app at the install path with the same bundle identifier (BundleHasStrictIdentifier)")
		configPath      = fs.String("config", "", "JSON build manifest; its keys are these flag names, and flags on the command line take precedence")
	)

	fs.Usage = func() {
		fmt.Fprintf(os.Stderr, "Usage: crate build [OPTIONS]\n\n")
		fmt.Fprintf(os.Stderr, "Options:\n")
		fs.PrintDefaults()
		fmt.Fprintf(os.Stderr, "\n  --scripts packs preinstall, postinstall and any helper files for those scripts.\n")
		fmt.Fprintf(os.Stderr, "  Extended attributes are stored as ._ AppleDouble sidecars unless --no-xattrs is set.\n")
		fmt.Fprintf(os.Stderr, "\nExamples:\n")
		fmt.Fprintf(os.Stderr, "  # Package a macOS app bundle (auto-detects version and id from Info.plist):\n")
		fmt.Fprintf(os.Stderr, "  crate build --app ./MyApp.app --output MyApp.pkg\n\n")
		fmt.Fprintf(os.Stderr, "  # Package a directory:\n")
		fmt.Fprintf(os.Stderr, "  crate build --inputdir ./app --output app.pkg --id com.example.app\n\n")
		fmt.Fprintf(os.Stderr, "  # Package a single binary:\n")
		fmt.Fprintf(os.Stderr, "  crate build --binary ./myapp --output myapp.pkg --id com.example.myapp\n\n")
		fmt.Fprintf(os.Stderr, "  # Build from a JSON manifest, overriding its version:\n")
		fmt.Fprintf(os.Stderr, "  crate build --config crate.json --version 2.0.1\n")
	}

	if err := fs.Parse(args); err != nil {
		return err
	}
	set := make(map[string]bool)
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	if *configPath != "" {
		if err := applyManifest(fs, *configPath, set); err != nil {
			return err
		}
	}

	inputCount := 0
	for _, input := range []string{*inputDir, *binary, *app} {
		if input != "" {
			inputCount++
		}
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

	var config pkg.BuildConfig
	switch {
	case *app != "":
		appAbs, err := directory(*app, "--app")
		if err != nil {
			return err
		}
		info, err := pkg.ParseInfoPlist(appAbs)
		if err != nil {
			return fmt.Errorf("failed to parse Info.plist: %w", err)
		}
		if !set["id"] {
			*identifier = info.Identifier
		}
		if !set["version"] {
			*version = pkg.PackageVersion(info.ShortVersion)
		}
		if !set["location"] {
			*installLocation = "/Applications"
		}
		config.App = appAbs
	case *binary != "":
		if !set["location"] {
			*installLocation = "/usr/local/bin"
		}
		binaryAbs, err := filepath.Abs(*binary)
		if err != nil {
			return fmt.Errorf("invalid binary path: %w", err)
		}
		info, err := os.Stat(binaryAbs)
		if err != nil {
			return fmt.Errorf("binary file does not exist: %w", err)
		}
		if info.IsDir() {
			return fmt.Errorf("--binary must be a file, not a directory (use --inputdir for directories)")
		}
		config.BinaryFile = binaryAbs
		config.BinaryPath = filepath.Base(binaryAbs)
		if *binaryPath != "" {
			config.BinaryPath = *binaryPath
		}
	default:
		if !set["location"] {
			*installLocation = "/usr/local"
		}
		dirAbs, err := directory(*inputDir, "--inputdir")
		if err != nil {
			return err
		}
		config.InputDir = dirAbs
	}

	if *identifier == "" {
		return fmt.Errorf("--id is required (or use --app to auto-detect from Info.plist)")
	}

	outputAbs, err := filepath.Abs(*output)
	if err != nil {
		return fmt.Errorf("invalid output path: %w", err)
	}
	if !strings.HasSuffix(outputAbs, ".pkg") {
		outputAbs += ".pkg"
	}
	config.OutputPath = outputAbs
	config.Identifier = *identifier
	config.Version = *version
	config.InstallLocation = *installLocation
	config.NoXattrs = *noXattrs
	config.Compression = *compression
	config.MinOSVersion = *minOSVersion
	var stats pkg.BuildStats
	config.Stats = &stats
	config.Rules = pkg.Rules{
		PostInstallAction:  *postinstall,
		Auth:               *auth,
		KeepPermissions:    !*overwritePerms,
		Relocatable:        *relocatable,
		NoVersionCheck:     !*versionChecked,
		BundleOverwrite:    *bundleOverwrite,
		NoStrictIdentifier: !*strictID,
	}
	if err := config.Rules.Validate(); err != nil {
		return err
	}
	if *scripts != "" {
		scriptsAbs, err := directory(*scripts, "--scripts")
		if err != nil {
			return err
		}
		config.ScriptsDir = scriptsAbs
	}

	fmt.Printf("Building package %s version %s...\n", *identifier, *version)
	if err := pkg.Build(config); err != nil {
		return fmt.Errorf("failed to build package: %w", err)
	}

	fmt.Printf("Package created successfully: %s\n", outputAbs)
	printStats(os.Stdout, stats)
	return nil
}

func directory(path, flag string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("invalid %s path: %w", flag, err)
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", fmt.Errorf("%s does not exist: %w", flag, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%s must be a directory", flag)
	}
	return abs, nil
}
