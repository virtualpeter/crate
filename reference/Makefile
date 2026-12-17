# crate-test reference package using packagesbuild command
#
# This Makefile builds:
# - crate-reference.pkg: Reference package built using macOS packagesbuild from whitebox.fr (http://s.sudre.free.fr/Packaging.html)
# - crate-candidate.pkg: Candidate package built using the crate tool for comparison

.PHONY: all clean help

# Default target: build both packages
all: build/crate-reference.pkg build/crate-candidate.pkg

# Ensure crate binary is built
../crate:
	$(MAKE) -C .. build

# Build candidate package using crate tool
build/crate-candidate.pkg: ../crate build/crate-reference.pkg
	../crate build --binary ../crate --output build/crate-candidate.pkg --id crate.test --version 0.1.0

# Build reference package using macOS packagesbuild
build/crate-reference.pkg: crate-reference.pkgproj
	@mkdir -p build
	packagesbuild --project crate-reference.pkgproj

clean:
	rm -rf build

help:
	@echo "Available targets:"
	@echo "  all              - Build both reference and candidate packages (default)"
	@echo "  build/crate-reference.pkg - Build reference package using packagesbuild"
	@echo "  build/crate-candidate.pkg - Build candidate package using crate tool"
	@echo "  clean            - Remove build artifacts"
	@echo ""
	@echo "The reference package is built using macOS packagesbuild tool."
	@echo "The candidate package is built using the crate tool for comparison."
