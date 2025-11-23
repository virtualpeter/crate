# XAR Backend Selection

crate supports multiple XAR archive creation backends, allowing you to choose between different implementations based on your needs.

## Available Backends

### 1. xardoz (Pure Go - Default Fallback)

**Type**: `xardoz`  
**Availability**: All platforms  
**Dependencies**: None (pure Go)

The xardoz backend uses the pure Go implementation from the `xardoz` module. This is the default fallback and works on all platforms.

**Advantages**:
- Cross-platform (works on Linux, macOS, Windows, etc.)
- No external dependencies
- Fast development cycle

**Limitations**:
- Not battle-tested like macOS libxar

### 2. libxar (macOS System Library)

**Type**: `libxar`  
**Availability**: macOS only  
**Dependencies**: macOS `xar` command-line tool (usually pre-installed)

The libxar backend uses the macOS system `xar` command-line tool, which uses libxar under the hood. This provides native macOS compatibility.

**Advantages**:
- Native macOS compatibility
- Battle-tested and reliable
- Uses the same library that macOS installer uses

**Limitations**:
- macOS only
- Requires `xar` command to be available in PATH

## Backend Selection

### Automatic Selection

By default, crate automatically selects the best available backend:

1. **On macOS**: Tries to use `libxar` (if `xar` command is available)
2. **Fallback**: Uses `xardoz` if libxar is not available or on non-macOS platforms

### Manual Selection

You can explicitly select a backend using the `CRATE_XAR_BACKEND` environment variable:

```bash
# Use xardoz (pure Go)
CRATE_XAR_BACKEND=xardoz crate build --input ./app --output app.pkg --id com.example.app

# Use libxar (macOS only)
CRATE_XAR_BACKEND=libxar crate build --input ./app --output app.pkg --id com.example.app
```

## Build Tags

You can control which backends are included at build time using Go build tags:

```bash
# Build with only xardoz backend (default, no tags needed)
go build -o crate .

# Build with only libxar backend (macOS only)
go build -tags libxar -o crate .

# Build with both backends (default on macOS)
go build -o crate .
```

### Build Tag Details

- **No tags** (default): Includes both backends, xardoz is always available
- **`libxar` tag**: Forces libxar backend on macOS (excludes xardoz backend)
- **`xardoz` tag**: Forces xardoz backend (excludes libxar backend)

## Recommended Usage

### For Development (macOS)

Use libxar backend for reliable package creation while refining xardoz separately:

```bash
export CRATE_XAR_BACKEND=libxar
crate build --input ./app --output app.pkg --id com.example.app
```

### For CI/CD (Linux)

Use xardoz backend for cross-platform builds:

```bash
export CRATE_XAR_BACKEND=xardoz
crate build --input ./app --output app.pkg --id com.example.app
```

### For Cross-Platform Development

Let crate automatically select (default behavior):

```bash
# Uses libxar on macOS if available, xardoz otherwise
crate build --input ./app --output app.pkg --id com.example.app
```

## Implementation Details

The backend selection happens in `internal/pkg/xar_backend.go`:

1. Checks `CRATE_XAR_BACKEND` environment variable first
2. Tries to initialize libxar backend (macOS only)
3. Falls back to xardoz backend if libxar is unavailable

The builder (`internal/pkg/builder.go`) uses the selected backend to create XAR archives.

