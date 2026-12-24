package main

import "testing"

func TestReleaseVersion(t *testing.T) {
	if got := releaseVersion("v1.2.3"); got != "v1.2.3" {
		t.Fatalf("tag: %q", got)
	}
	if got := releaseVersion("(devel)"); got != "" {
		t.Fatalf("devel: %q", got)
	}
	if got := releaseVersion("v0.0.0-20261224101504-26c5e03abcde"); got != "" {
		t.Fatalf("pseudo: %q", got)
	}
	if got := releaseVersion("v0.0.0-20261224104433-26c5e03cf09c+dirty"); got != "" {
		t.Fatalf("dirty pseudo: %q", got)
	}
}

func TestCrateVersionNotPlaceholder(t *testing.T) {
	got := crateVersion()
	if got == "" || got == "0.1.0" {
		t.Fatalf("version=%q", got)
	}
}
