package cmd

import (
	"flag"
	"fmt"
	"strings"

	"crate/internal/pkg"
)

type saveFlag struct {
	set  bool
	path string
}

func (s *saveFlag) String() string {
	if s == nil {
		return ""
	}
	return s.path
}
func (s *saveFlag) IsBoolFlag() bool { return true }
func (s *saveFlag) Set(v string) error {
	s.set = true
	if v != "" && v != "true" {
		s.path = strings.TrimPrefix(v, "=")
	}
	return nil
}

type archiveCLI struct {
	save  saveFlag
	trace bool
	args  []string
}

func parseArchiveCLI(name string, args []string) (archiveCLI, error) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	var cli archiveCLI
	fs.Var(&cli.save, "save", "Keep a URL download; --save=PATH writes that file")
	fs.BoolVar(&cli.trace, "trace", false, "Print fetches, archive opens and build steps")
	if err := fs.Parse(args); err != nil {
		return cli, err
	}
	cli.args = fs.Args()
	if cli.trace {
		pkg.SetTrace(true)
	}
	return cli, nil
}

func withArchiveSession(cli archiveCLI, fn func(*pkg.ArchiveSession) error) (err error) {
	sess := pkg.NewArchiveSession()
	sess.SetSave(pkg.SaveOption{Set: cli.save.set, Path: cli.save.path})
	defer func() {
		if ferr := sess.Finish(); ferr != nil && err == nil {
			err = ferr
		}
	}()
	return fn(sess)
}

func resolveCLIArg(sess *pkg.ArchiveSession, arg string) (string, error) {
	local, err := sess.Resolve(arg)
	if err != nil {
		return "", err
	}
	if local != arg {
		pkg.Tracef("resolve %s -> %s", arg, local)
	}
	return local, nil
}

func needArgs(cmd string, args []string, min, max int) error {
	if len(args) < min || len(args) > max {
		return fmt.Errorf("usage: crate %s", cmd)
	}
	return nil
}
