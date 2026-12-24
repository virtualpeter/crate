package cmd

import (
	"crate/internal/pkg"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type stringList []string

func (s *stringList) String() string { return strings.Join(*s, " ") }
func (s *stringList) Set(v string) error {
	*s = append(*s, v)
	return nil
}

type writeFlag struct {
	set  bool
	path string
}

func (w *writeFlag) String() string {
	if w == nil {
		return ""
	}
	return w.path
}
func (w *writeFlag) IsBoolFlag() bool { return true }
func (w *writeFlag) Set(v string) error {
	w.set = true
	if v != "" && v != "true" {
		w.path = v
	}
	return nil
}

type settings struct {
	apps, dirs, bins, files                         []sourceItem
	output, version, location, binaryPath, scripts  string
	compression, minOS, postinstall, auth, bundleOW string
	owner                                           string
	metadata                                        []pkg.MetaRule
	noXattrs, overwritePerms, relocatable           bool
	versionChecked, strictID                        bool
	set                                             map[string]bool
}

func defaultSettings() settings {
	return settings{
		version:        "1.0.0",
		compression:    "legacy",
		postinstall:    "none",
		auth:           "root",
		overwritePerms: true,
		versionChecked: true,
		bundleOW:       "upgrade",
		strictID:       true,
		set:            make(map[string]bool),
	}
}

// BuildCommand handles the build subcommand
func BuildCommand(args []string) (err error) {
	fs := flag.NewFlagSet("build", flag.ExitOnError)
	var (
		apps            stringList
		dirs            stringList
		bins            stringList
		files           stringList
		output          = fs.String("output", "", "Output .pkg file path (default: {id}-{version}.pkg)")
		identifier      = fs.String("id", "", "Package identifier, or with --config the package to build. Defaults to CFBundleIdentifier with a single --app")
		version         = fs.String("version", "1.0.0", "Package version. Defaults to CFBundleShortVersionString with a single --app")
		installLocation = fs.String("location", "", "Installation location for a single bare --app, --inputdir or --binary")
		binaryPath      = fs.String("binary-path", "", "Install path for a single bare --binary, relative to --location. Default: binary filename")
		scripts         = fs.String("scripts", "", "Directory of install scripts and helper files, like pkgbuild --scripts")
		noXattrs        = fs.Bool("no-xattrs", false, "Omit AppleDouble extended-attribute sidecars")
		compression     = fs.String("compression", "legacy", "Payload compression: legacy or gzip (default), pbzx, or latest (pbzx unless --min-os-version is before 10.10)")
		minOSVersion    = fs.String("min-os-version", "", "Minimum macOS version recorded in PackageInfo (12.0 with pbzx when unset)")
		postinstall     = fs.String("postinstall-action", "none", "Action after installation: none, logout, restart or shutdown")
		auth            = fs.String("auth", "root", "Authorization Installer requires: root or none")
		overwritePerms  = fs.Bool("overwrite-permissions", true, "Replace the permissions of existing files and directories with the payload's")
		owner           = fs.String("owner", "root:wheel", "Default payload owner as user:group; names root, wheel, admin and staff, or numbers")
		relocatable     = fs.Bool("relocatable", false, "Update top-level bundles where the user has moved them (BundleIsRelocatable)")
		versionChecked  = fs.Bool("version-checked", true, "Skip a top-level bundle when a newer version is installed (BundleIsVersionChecked)")
		bundleOverwrite = fs.String("bundle-overwrite", "upgrade", "Existing top-level bundles: upgrade (replace), update (overwrite, keep extra files) or none (BundleOverwriteAction)")
		strictID        = fs.Bool("strict-identifier", true, "Only replace an app at the install path with the same bundle identifier (BundleHasStrictIdentifier)")
		configPath      = fs.String("config", "", "JSON manifest of packages nested by id; --id selects one package")
		write           writeFlag
		save            saveFlag
		trace           = fs.Bool("trace", false, "Print fetches, archive opens and build steps")
	)
	fs.Var(&apps, "app", "macOS bundle, optionally dest==src; repeatable (reads Info.plist when it is the only --app)")
	fs.Var(&dirs, "inputdir", "Directory whose contents are installed, optionally dest==src; repeatable")
	fs.Var(&bins, "binary", "Single binary file, optionally dest==src; repeatable")
	fs.Var(&files, "file", "File or symlink as dest==src; repeatable")
	fs.Var(&write, "write", "Write nested JSON config to stdout, or --write=PATH to a file; does not build")
	fs.Var(&save, "save", "Keep a URL download; --save=PATH writes that file")

	fs.Usage = func() {
		fmt.Fprintf(os.Stderr, "Usage: crate build [OPTIONS]\n\n")
		fmt.Fprintf(os.Stderr, "Options:\n")
		fs.PrintDefaults()
		fmt.Fprintf(os.Stderr, "\n  Source flags are repeatable and accept dest==src, for example --file /private/etc/paths.d/myapp==./myapp.paths.\n")
		fmt.Fprintf(os.Stderr, "  --scripts packs preinstall, postinstall and any helper files for those scripts.\n")
		fmt.Fprintf(os.Stderr, "  Extended attributes are stored as ._ AppleDouble sidecars unless --no-xattrs is set.\n")
		fmt.Fprintf(os.Stderr, "\nExamples:\n")
		fmt.Fprintf(os.Stderr, "  # Package a macOS app bundle (auto-detects version and id from Info.plist):\n")
		fmt.Fprintf(os.Stderr, "  crate build --app ./MyApp.app --output MyApp.pkg\n\n")
		fmt.Fprintf(os.Stderr, "  # Package an app with Library files and a paths.d helper:\n")
		fmt.Fprintf(os.Stderr, "  crate build --app /Applications==./MyApp.app --inputdir /Library==./Library --file /private/etc/paths.d/myapp==./myapp.paths --id com.example.myapp\n\n")
		fmt.Fprintf(os.Stderr, "  # Build every package in a JSON manifest, or one package:\n")
		fmt.Fprintf(os.Stderr, "  crate build --config crate.json\n")
		fmt.Fprintf(os.Stderr, "  crate build --config crate.json --id com.example.myapp --version 2.0.1\n")
	}

	if err := fs.Parse(args); err != nil {
		return err
	}
	if *trace {
		pkg.SetTrace(true)
	}
	cli := defaultSettings()
	cli.apps, cli.dirs, cli.bins, cli.files = cliSources(apps), cliSources(dirs), cliSources(bins), cliSources(files)
	cli.output, cli.version, cli.location, cli.binaryPath, cli.scripts = *output, *version, *installLocation, *binaryPath, *scripts
	cli.compression, cli.minOS, cli.postinstall, cli.auth, cli.bundleOW = *compression, *minOSVersion, *postinstall, *auth, *bundleOverwrite
	cli.owner = *owner
	cli.noXattrs, cli.overwritePerms, cli.relocatable = *noXattrs, *overwritePerms, *relocatable
	cli.versionChecked, cli.strictID = *versionChecked, *strictID
	fs.Visit(func(f *flag.Flag) { cli.set[f.Name] = true })

	var packages []configPackage
	configBase := ""
	if *configPath != "" {
		packages, configBase, err = loadConfig(*configPath)
		if err != nil {
			return err
		}
	}

	sess := pkg.NewArchiveSession()
	sess.SetSave(pkg.SaveOption{Set: save.set, Path: save.path})
	defer func() {
		if ferr := sess.Finish(); ferr != nil && err == nil {
			err = ferr
		}
	}()
	var jobs []job
	jobs, err = planJobs(*configPath, *identifier, cli, packages, configBase, write.set, sess)
	if err != nil {
		return err
	}
	if write.set {
		out := make([]configPackage, len(jobs))
		for i, job := range jobs {
			out[i] = configPackage{id: job.id, values: job.writeValues}
		}
		return writeConfig(write.path, out)
	}

	seenOut := make(map[string]string)
	for _, job := range jobs {
		if prev, ok := seenOut[job.output]; ok {
			return fmt.Errorf("packages %s and %s both write %s", prev, job.id, job.output)
		}
		seenOut[job.output] = job.id
		sess.SetPackageName(job.id, job.settings.version)
		if err := buildJob(job, sess); err != nil {
			return err
		}
	}
	return nil
}

type job struct {
	id          string
	settings    settings
	output      string
	writeValues map[string]any
	configBase  string
}

func planJobs(configPath, identifier string, cli settings, packages []configPackage, configBase string, writing bool, sess *pkg.ArchiveSession) ([]job, error) {
	if configPath == "" {
		s := cli
		id, err := resolveCLIID(identifier, s, sess)
		if err != nil {
			return nil, err
		}
		j, err := finishJob(id, s, "", writing, sess)
		if err != nil {
			return nil, err
		}
		j.writeValues = cliWriteValues(id, cli)
		return []job{j}, nil
	}

	selected := packages
	overrides := len(packages) == 1 || identifier != ""
	if identifier != "" {
		selected = nil
		for _, p := range packages {
			if p.id == identifier {
				selected = []configPackage{p}
				break
			}
		}
		if selected == nil {
			return nil, fmt.Errorf("--config %s: no package %q", configPath, identifier)
		}
	} else if len(packages) > 1 {
		if err := rejectPackageFlags(cli); err != nil {
			return nil, err
		}
	}

	jobs := make([]job, 0, len(selected))
	for _, p := range selected {
		s := defaultSettings()
		if overrides {
			s = cli
			s.apps, s.dirs, s.bins, s.files = slices.Clone(cli.apps), slices.Clone(cli.dirs), slices.Clone(cli.bins), slices.Clone(cli.files)
			s.metadata = slices.Clone(cli.metadata)
			s.set = cloneSet(cli.set)
		}
		resolved := resolvePackagePaths(configBase, p.values)
		if err := applyPackageSettings(&s, resolved, overrides); err != nil {
			return nil, err
		}
		j, err := finishJob(p.id, s, configBase, writing, sess)
		if err != nil {
			return nil, err
		}
		j.writeValues = mergedWriteValues(p.values, cli, overrides)
		j.configBase = configBase
		jobs = append(jobs, j)
	}
	return jobs, nil
}

func rejectPackageFlags(cli settings) error {
	for name := range cli.set {
		switch name {
		case "config", "write", "save", "trace":
		default:
			return fmt.Errorf("--%s cannot be used with a multi-package --config unless --id selects one package", name)
		}
	}
	return nil
}

func applyPackageSettings(s *settings, values map[string]any, overrides bool) error {
	applySources := func(key string, dst *[]sourceItem) error {
		if overrides && s.set[key] {
			return nil
		}
		value, ok := values[key]
		if !ok {
			return nil
		}
		items, err := sourceListValue(key, value)
		if err != nil {
			return err
		}
		*dst = items
		s.set[key] = true
		return nil
	}
	for _, pair := range []struct {
		key string
		dst *[]sourceItem
	}{
		{"app", &s.apps}, {"inputdir", &s.dirs}, {"binary", &s.bins}, {"file", &s.files},
	} {
		if err := applySources(pair.key, pair.dst); err != nil {
			return err
		}
	}

	applyString := func(key string, dst *string) error {
		if overrides && s.set[key] {
			return nil
		}
		value, ok := values[key]
		if !ok {
			return nil
		}
		str, ok := value.(string)
		if !ok {
			return fmt.Errorf("%s must be a string", key)
		}
		*dst = str
		s.set[key] = true
		return nil
	}
	for _, pair := range []struct {
		key string
		dst *string
	}{
		{"output", &s.output}, {"version", &s.version}, {"location", &s.location},
		{"binary-path", &s.binaryPath}, {"scripts", &s.scripts}, {"compression", &s.compression},
		{"min-os-version", &s.minOS}, {"postinstall-action", &s.postinstall}, {"auth", &s.auth},
		{"bundle-overwrite", &s.bundleOW}, {"owner", &s.owner},
	} {
		if err := applyString(pair.key, pair.dst); err != nil {
			return err
		}
	}
	if !(overrides && s.set["metadata"]) {
		if value, ok := values["metadata"]; ok {
			rules, err := metadataValue(value)
			if err != nil {
				return err
			}
			s.metadata = rules
			s.set["metadata"] = true
		}
	}
	applyBool := func(key string, dst *bool) error {
		if overrides && s.set[key] {
			return nil
		}
		value, ok := values[key]
		if !ok {
			return nil
		}
		switch v := value.(type) {
		case bool:
			*dst = v
		case string:
			if v != "true" && v != "false" {
				return fmt.Errorf("%s must be a boolean", key)
			}
			*dst = v == "true"
		default:
			return fmt.Errorf("%s must be a boolean", key)
		}
		s.set[key] = true
		return nil
	}
	for _, pair := range []struct {
		key string
		dst *bool
	}{
		{"no-xattrs", &s.noXattrs}, {"overwrite-permissions", &s.overwritePerms},
		{"relocatable", &s.relocatable}, {"version-checked", &s.versionChecked},
		{"strict-identifier", &s.strictID},
	} {
		if err := applyBool(pair.key, pair.dst); err != nil {
			return err
		}
	}
	return nil
}

func parseCLIAppInfo(s settings, sess *pkg.ArchiveSession) (pkg.BundleInfo, error) {
	src, err := parseSourceItem(pkg.SourceApp, s.apps[0])
	if err != nil {
		return pkg.BundleInfo{}, err
	}
	if sess != nil {
		return sess.ParseInfoPlist(src.Src)
	}
	return pkg.ParseInfoPlist(src.Src)
}

func cliAppSrc(s settings) (pkg.Source, error) {
	if len(s.apps) != 1 {
		return pkg.Source{}, fmt.Errorf("single --app required")
	}
	return parseSourceItem(pkg.SourceApp, s.apps[0])
}

func resolveCLIPayload(s settings, sess *pkg.ArchiveSession) (string, bool, error) {
	src, err := cliAppSrc(s)
	if err != nil {
		return "", false, err
	}
	resolved := src.Src
	if sess != nil {
		resolved, err = sess.ResolvePayload(src.Src)
	} else {
		resolved, err = pkg.ResolvePayload(src.Src)
	}
	if err != nil {
		return "", false, err
	}
	return resolved, pkg.IsPkgSource(resolved), nil
}

func resolveCLIID(identifier string, s settings, sess *pkg.ArchiveSession) (string, error) {
	if identifier != "" {
		return identifier, nil
	}
	if len(s.apps) == 1 && sourceCount(s) >= 1 {
		resolved, isPkg, err := resolveCLIPayload(s, sess)
		if err != nil {
			return "", err
		}
		if isPkg {
			var meta pkg.PackageMeta
			if sess != nil {
				meta, err = sess.ReadPackageMeta(resolved)
			} else {
				meta, err = pkg.ReadPackageMeta(resolved)
			}
			if err != nil {
				return "", fmt.Errorf("failed to parse package metadata: %w", err)
			}
			if meta.Identifier == "" {
				return "", fmt.Errorf("--id is required (or use a single --app to auto-detect from the package)")
			}
			return meta.Identifier, nil
		}
		info, err := parseCLIAppInfo(s, sess)
		if err != nil {
			return "", fmt.Errorf("failed to parse Info.plist: %w", err)
		}
		if info.Identifier == "" {
			return "", fmt.Errorf("--id is required (or use a single --app to auto-detect from Info.plist)")
		}
		return info.Identifier, nil
	}
	return "", fmt.Errorf("--id is required (or use a single --app to auto-detect from Info.plist)")
}

func finishJob(id string, s settings, configBase string, writing bool, sess *pkg.ArchiveSession) (job, error) {
	if sourceCount(s) == 0 {
		return job{}, fmt.Errorf("one of --app, --inputdir, --binary, or --file is required")
	}
	if _, err := resolvedSources(s); err != nil {
		return job{}, err
	}
	if _, _, err := pkg.ParseOwner(s.owner); err != nil {
		return job{}, err
	}
	version := s.version
	passthrough := false
	var payload string
	if len(s.apps) == 1 && sourceCount(s) == 1 {
		resolved, isPkg, err := resolveCLIPayload(s, sess)
		if err != nil {
			return job{}, err
		}
		passthrough = isPkg
		payload = resolved
	}
	if passthrough {
		if err := rejectPassthrough(s); err != nil {
			return job{}, err
		}
		if !s.set["version"] {
			var meta pkg.PackageMeta
			var err error
			if sess != nil {
				meta, err = sess.ReadPackageMeta(payload)
			} else {
				meta, err = pkg.ReadPackageMeta(payload)
			}
			if err != nil {
				return job{}, fmt.Errorf("failed to parse package metadata: %w", err)
			}
			version = meta.Version
		}
	} else if !s.set["version"] && len(s.apps) == 1 {
		info, err := parseCLIAppInfo(s, sess)
		if err != nil {
			return job{}, fmt.Errorf("failed to parse Info.plist: %w", err)
		}
		version = pkg.PackageVersion(info.ShortVersion)
	}
	s.version = version
	output := s.output
	if output == "" {
		if passthrough {
			output = pkg.PkgBase(payload)
		} else {
			if err := safeOutputName(id, version); err != nil {
				return job{}, err
			}
			output = id + "-" + version + ".pkg"
		}
		if configBase != "" {
			output = filepath.Join(configBase, output)
		}
	}
	if writing {
		return job{id: id, settings: s, output: output}, nil
	}
	outputAbs, err := filepath.Abs(output)
	if err != nil {
		return job{}, fmt.Errorf("invalid output path: %w", err)
	}
	if !strings.HasSuffix(outputAbs, ".pkg") {
		outputAbs += ".pkg"
	}
	return job{id: id, settings: s, output: outputAbs}, nil
}

func sourceCount(s settings) int {
	return len(s.apps) + len(s.dirs) + len(s.bins) + len(s.files)
}

func cliSources(args []string) []sourceItem {
	out := make([]sourceItem, len(args))
	for i, arg := range args {
		out[i] = sourceItem{arg: arg}
	}
	return out
}

func parseSourceItem(kind string, item sourceItem) (pkg.Source, error) {
	var src pkg.Source
	var err error
	if item.object {
		if item.dest == "" {
			src, err = pkg.ParseSourceArg(kind, item.src)
		} else {
			src, err = pkg.ParseSourceArg(kind, item.dest+"=="+item.src)
		}
	} else {
		src, err = pkg.ParseSourceArg(kind, item.arg)
	}
	if err != nil {
		return pkg.Source{}, err
	}
	src.Owner, src.Mode, src.FileMode, src.DirMode = item.owner, item.mode, item.fileMode, item.dirMode
	src.Xattrs, src.XattrsSet = item.xattrs, item.xattrsSet
	return src, nil
}

func resolvedSources(s settings) ([]pkg.Source, error) {
	var sources []pkg.Source
	add := func(kind string, items []sourceItem) error {
		for _, item := range items {
			src, err := parseSourceItem(kind, item)
			if err != nil {
				return err
			}
			sources = append(sources, src)
		}
		return nil
	}
	if err := add(pkg.SourceApp, s.apps); err != nil {
		return nil, err
	}
	if err := add(pkg.SourceInputDir, s.dirs); err != nil {
		return nil, err
	}
	if err := add(pkg.SourceBinary, s.bins); err != nil {
		return nil, err
	}
	if err := add(pkg.SourceFile, s.files); err != nil {
		return nil, err
	}
	return sources, nil
}

func compatBuild(sources []pkg.Source) bool {
	return len(sources) == 1 && sources[0].Kind != pkg.SourceFile && sources[0].Dest == ""
}

func rejectPassthrough(s settings) error {
	if sourceCount(s) != 1 || len(s.apps) != 1 {
		return fmt.Errorf("a vendor .pkg cannot be combined with other sources")
	}
	src, err := parseSourceItem(pkg.SourceApp, s.apps[0])
	if err != nil {
		return err
	}
	if src.Dest != "" {
		return fmt.Errorf("a vendor .pkg cannot be installed with dest==src")
	}
	for _, name := range []string{"scripts", "compression", "location"} {
		if s.set[name] {
			return fmt.Errorf("--%s cannot be used when copying a vendor .pkg", name)
		}
	}
	return nil
}

func buildJob(j job, sess *pkg.ArchiveSession) error {
	s := j.settings
	if len(s.apps) == 1 && sourceCount(s) == 1 {
		resolved, isPkg, err := resolveCLIPayload(s, sess)
		if err != nil {
			return err
		}
		if isPkg {
			if err := rejectPassthrough(s); err != nil {
				return err
			}
			fmt.Printf("Copying package %s version %s...\n", j.id, s.version)
			if err := pkg.CopyVendorPackage(resolved, j.output, sess); err != nil {
				return fmt.Errorf("failed to copy package: %w", err)
			}
			fmt.Printf("Package created successfully: %s\n", j.output)
			return nil
		}
	}
	sources, err := resolvedSources(s)
	if err != nil {
		return err
	}
	compat := compatBuild(sources)
	if !compat && (s.set["location"] || s.location != "") {
		return fmt.Errorf("--location applies only to a single bare --app, --inputdir or --binary")
	}
	if !compat && s.binaryPath != "" {
		return fmt.Errorf("--binary-path applies only to a single bare --binary")
	}

	config := pkg.BuildConfig{
		Sources:      sources,
		Identifier:   j.id,
		Version:      s.version,
		NoXattrs:     s.noXattrs,
		Compression:  s.compression,
		MinOSVersion: s.minOS,
		OutputPath:   j.output,
		Owner:        s.owner,
		Metadata:     s.metadata,
		Rules: pkg.Rules{
			PostInstallAction:  s.postinstall,
			Auth:               s.auth,
			KeepPermissions:    !s.overwritePerms,
			Relocatable:        s.relocatable,
			NoVersionCheck:     !s.versionChecked,
			BundleOverwrite:    s.bundleOW,
			NoStrictIdentifier: !s.strictID,
		},
	}
	if compat {
		switch sources[0].Kind {
		case pkg.SourceApp:
			appAbs, err := appSource(sources[0].Src)
			if err != nil {
				return err
			}
			config.Sources[0].Src = appAbs
			if !s.set["location"] {
				s.location = "/Applications"
			}
		case pkg.SourceBinary:
			if !s.set["location"] {
				s.location = "/usr/local/bin"
			}
			if pkg.IsRemote(sources[0].Src) {
				config.BinaryPath = pkg.RemoteBase(sources[0].Src)
			} else {
				binaryAbs, err := filepath.Abs(sources[0].Src)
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
				config.Sources[0].Src = binaryAbs
				config.BinaryPath = filepath.Base(binaryAbs)
			}
			if s.binaryPath != "" {
				config.BinaryPath = s.binaryPath
			}
		default:
			if !s.set["location"] {
				s.location = "/usr/local"
			}
			dirAbs, err := directory(sources[0].Src, "--inputdir")
			if err != nil {
				return err
			}
			config.Sources[0].Src = dirAbs
		}
		config.InstallLocation = s.location
	} else {
		for i, src := range sources {
			abs, err := absSource(src.Src)
			if err != nil {
				return fmt.Errorf("invalid %s path: %w", src.Kind, err)
			}
			config.Sources[i].Src = abs
		}
		config.InstallLocation = "/"
	}
	if err := config.Rules.Validate(); err != nil {
		return err
	}
	if s.scripts != "" {
		scriptsAbs, err := directory(s.scripts, "--scripts")
		if err != nil {
			return err
		}
		config.ScriptsDir = scriptsAbs
	}
	var stats pkg.BuildStats
	config.Stats = &stats
	fmt.Printf("Building package %s version %s...\n", j.id, s.version)
	build := pkg.Build
	if sess != nil {
		build = sess.Build
	}
	if err := build(config); err != nil {
		return fmt.Errorf("failed to build package: %w", err)
	}
	fmt.Printf("Package created successfully: %s\n", j.output)
	printStats(os.Stdout, stats)
	return nil
}

func safeOutputName(id, version string) error {
	if id == "" || version == "" || strings.Contains(id, "/") || strings.Contains(version, "/") || id == "." || id == ".." || version == "." || version == ".." {
		return fmt.Errorf("cannot derive output name from id %q and version %q", id, version)
	}
	return nil
}

func cliWriteValues(id string, cli settings) map[string]any {
	values := make(map[string]any)
	putSources := func(key string, list []sourceItem) {
		if len(list) == 0 {
			return
		}
		written := make([]any, len(list))
		objects := false
		for i, item := range list {
			if item.object || item.hasMeta() {
				objects = true
				written[i] = sourceWriteValue(item)
			} else {
				written[i] = item.spec()
			}
		}
		if !objects {
			if len(list) == 1 {
				values[key] = list[0].spec()
				return
			}
			strs := make([]string, len(list))
			for i, item := range list {
				strs[i] = item.spec()
			}
			values[key] = strs
			return
		}
		if len(list) == 1 {
			values[key] = written[0]
			return
		}
		values[key] = written
	}
	putSources("app", cli.apps)
	putSources("inputdir", cli.dirs)
	putSources("binary", cli.bins)
	putSources("file", cli.files)
	put := func(key, value string) {
		if cli.set[key] {
			values[key] = value
		}
	}
	put("output", cli.output)
	put("version", cli.version)
	put("location", cli.location)
	put("binary-path", cli.binaryPath)
	put("scripts", cli.scripts)
	put("compression", cli.compression)
	put("min-os-version", cli.minOS)
	put("postinstall-action", cli.postinstall)
	put("auth", cli.auth)
	put("bundle-overwrite", cli.bundleOW)
	put("owner", cli.owner)
	if cli.set["metadata"] && len(cli.metadata) > 0 {
		values["metadata"] = cli.metadata
	}
	putBool := func(key string, value bool) {
		if cli.set[key] {
			values[key] = value
		}
	}
	putBool("no-xattrs", cli.noXattrs)
	putBool("overwrite-permissions", cli.overwritePerms)
	putBool("relocatable", cli.relocatable)
	putBool("version-checked", cli.versionChecked)
	putBool("strict-identifier", cli.strictID)
	_ = id
	return values
}

func mergedWriteValues(raw map[string]any, cli settings, overrides bool) map[string]any {
	values := make(map[string]any, len(raw))
	for key, value := range raw {
		values[key] = value
	}
	if !overrides {
		return values
	}
	cliValues := cliWriteValues("", cli)
	for key, value := range cliValues {
		values[key] = value
	}
	return values
}

func sourceWriteValue(item sourceItem) map[string]any {
	obj := map[string]any{"src": item.src}
	if item.src == "" {
		obj["src"] = item.spec()
		if dest, src, ok := strings.Cut(item.spec(), "=="); ok {
			obj["dest"], obj["src"] = dest, src
		}
	}
	if item.dest != "" {
		obj["dest"] = item.dest
	}
	if item.owner != "" {
		obj["owner"] = item.owner
	}
	if item.mode != "" {
		obj["mode"] = item.mode
	}
	if item.fileMode != "" {
		obj["file-mode"] = item.fileMode
	}
	if item.dirMode != "" {
		obj["dir-mode"] = item.dirMode
	}
	if item.xattrsSet {
		attrs := make(map[string]any, len(item.xattrs))
		for name, value := range item.xattrs {
			attrs[name] = value
		}
		obj["xattrs"] = attrs
	}
	return obj
}

func cloneSet(set map[string]bool) map[string]bool {
	out := make(map[string]bool, len(set))
	for key, value := range set {
		out[key] = value
	}
	return out
}

func appSource(path string) (string, error) {
	if pkg.IsRemote(path) {
		return path, nil
	}
	if image, inner, ok := pkg.SplitArchive(path); ok {
		abs, err := filepath.Abs(image)
		if err != nil {
			return "", fmt.Errorf("invalid --app path: %w", err)
		}
		if inner == "" {
			return abs, nil
		}
		return abs + ":" + inner, nil
	}
	return directory(path, "--app")
}

func absSource(path string) (string, error) {
	if pkg.IsRemote(path) {
		return path, nil
	}
	if image, inner, ok := pkg.SplitArchive(path); ok {
		abs, err := filepath.Abs(image)
		if err != nil {
			return "", err
		}
		if inner == "" {
			return abs, nil
		}
		return abs + ":" + inner, nil
	}
	return filepath.Abs(path)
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
