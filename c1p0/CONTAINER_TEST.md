# Testing c1p0 in Linux ARM64 Container

This document describes how to test c1p0 in a Linux ARM64 container using Apple Container or Docker.

## Quick Test

If you have Apple Container system set up, you can run the test script directly:

```bash
# In your Apple Container Linux ARM64 environment
cd /path/to/c1p0
./test-linux.sh
```

## Manual Testing Steps

1. **Enter your Linux ARM64 container** (using your Apple Container system)

2. **Build c1p0**:
   ```bash
   cd /path/to/c1p0
   go build -o c1p0 ./cmd/c1p0
   ```

3. **Run basic tests**:
   ```bash
   # Create test directory
   mkdir -p testdir/subdir
   echo "Hello, World!" > testdir/file1.txt
   echo "Test content" > testdir/subdir/file2.txt

   # Create archive
   ./c1p0 -o -F test.cpio testdir -v

   # Verify archive
   ls -lh test.cpio
   head -c 6 test.cpio  # Should output: 070701
   
   # Extract (if cpio is available)
   mkdir extracted
   cd extracted
   cpio -id < ../test.cpio
   ls -R
   ```

4. **Run Go tests**:
   ```bash
   go test ./... -v
   ```

## What to Verify

- ✓ Binary builds successfully on Linux ARM64
- ✓ CPIO archives are created correctly (magic "070701")
- ✓ Archives can be extracted by cpio command (if available)
- ✓ All Go tests pass (excluding macOS-specific tests)
- ✓ Archives created on Linux are compatible with macOS cpio

## Expected Behavior

- **On Linux**: Tests should pass except for `TestCompareWithMacOSCPIO` and `TestMacOSCPIOCompatibility` (which skip on non-macOS)
- **Archive format**: Should be identical regardless of build platform
- **Cross-platform**: Archives created on Linux should work on macOS and vice versa

## Using Docker (Alternative)

If you prefer Docker/Podman instead of Apple Container:

```bash
cd c1p0
make test-linux
```

This will:
1. Build a Docker image with c1p0
2. Run tests in a Linux ARM64 container
3. Verify cross-platform compatibility

