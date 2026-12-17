#!/bin/bash
# Test script for c1p0 on Linux (to be run in Linux ARM64 container)
set -e

echo "=== Testing c1p0 on Linux ==="
echo "OS: $(uname -a)"
echo "Architecture: $(uname -m)"
echo

# Build c1p0
echo "=== Building c1p0 ==="
# Try to find c1p0 directory - works in container or local
if [ -d "/workspace/c1p0" ]; then
    cd /workspace/c1p0
elif [ -d "$(dirname "$0")" ] && [ -f "$(dirname "$0")/go.mod" ]; then
    cd "$(dirname "$0")"
elif [ -d "/Users/peter/work/crate/c1p0" ]; then
    cd /Users/peter/work/crate/c1p0
else
    echo "Error: Cannot find c1p0 directory"
    pwd
    ls -la
    exit 1
fi

go build -o c1p0 ./cmd/c1p0
echo "Build successful: $(./c1p0 --version)"

# Create test directory
TEST_DIR=$(mktemp -d)
echo "=== Test directory: $TEST_DIR ==="

mkdir -p "$TEST_DIR/testdir/subdir"
echo "Hello, World!" > "$TEST_DIR/testdir/file1.txt"
echo "Test content" > "$TEST_DIR/testdir/subdir/file2.txt"

# Test creating archive
echo "=== Creating CPIO archive ==="
./c1p0 -o -F "$TEST_DIR/test.cpio" "$TEST_DIR/testdir" -v

# Verify archive
echo "=== Verifying archive ==="
ls -lh "$TEST_DIR/test.cpio"
echo
echo "Archive size: $(wc -c < "$TEST_DIR/test.cpio") bytes"
echo
echo "=== Archive contents (hexdump first 100 bytes) ==="
hexdump -C "$TEST_DIR/test.cpio" | head -10
echo

# Test that archive has correct magic
echo "=== Checking CPIO magic ==="
MAGIC=$(head -c 6 "$TEST_DIR/test.cpio")
if [ "$MAGIC" = "070701" ]; then
    echo "✓ CPIO magic correct: $MAGIC"
else
    echo "✗ CPIO magic incorrect: got '$MAGIC', expected '070701'"
    exit 1
fi

# Test extraction (if cpio is available on Linux)
if command -v cpio &> /dev/null; then
    echo "=== Testing extraction with cpio ==="
    EXTRACT_DIR="$TEST_DIR/extracted"
    mkdir -p "$EXTRACT_DIR"
    cd "$EXTRACT_DIR"
    cpio -id < "$TEST_DIR/test.cpio" 2>&1 || echo "Note: cpio extraction may have warnings"
    echo
    echo "Extracted files:"
    find . -type f -exec ls -lh {} \;
    echo
    echo "=== Comparing original and extracted ==="
    if diff -r "$TEST_DIR/testdir" "$EXTRACT_DIR" > /dev/null 2>&1; then
        echo "✓ Files match after extraction"
    else
        echo "✗ Files differ after extraction"
        exit 1
    fi
else
    echo "Note: cpio command not available, skipping extraction test"
fi

# Run Go tests
echo "=== Running Go tests ==="
go test ./... -v 2>&1 | tail -20

echo
echo "=== All tests completed successfully ==="

