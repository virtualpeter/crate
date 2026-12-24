package pkg

import (
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf16"
)

// BundleInfo holds the Info.plist values that pkgbuild records for a bundle.
type BundleInfo struct {
	Identifier   string // CFBundleIdentifier
	ShortVersion string // CFBundleShortVersionString
	Version      string // CFBundleVersion
}

// SourceVersion returns the app CFBundleShortVersionString, or the vendor
// package version when src is a .pkg or a disk image that holds one.
func SourceVersion(src string) (string, error) {
	return sourceVersion(src, nil)
}

func sourceVersion(src string, sess *ArchiveSession) (string, error) {
	if sess != nil {
		resolved, err := sess.Resolve(src)
		if err != nil {
			return "", err
		}
		src = resolved
	}
	resolved, err := resolvePayloadSourceSession(src, sess)
	if err != nil {
		return "", err
	}
	if IsPkgSource(resolved) {
		meta, err := readPackageMeta(resolved, sess)
		if err != nil {
			return "", err
		}
		return meta.Version, nil
	}
	return appVersion(resolved)
}

// AppVersion returns CFBundleShortVersionString from an app bundle, or from
// the sole top-level app in a disk image. CFBundleVersion is used when the
// short version is missing.
func AppVersion(appPath string) (string, error) {
	return appVersion(appPath)
}

func appVersion(appPath string) (string, error) {
	info, err := ParseInfoPlist(appPath)
	if err != nil {
		return "", err
	}
	if info.ShortVersion != "" {
		return info.ShortVersion, nil
	}
	if info.Version != "" {
		return info.Version, nil
	}
	return "", fmt.Errorf("%s: CFBundleShortVersionString not found in Info.plist", appPath)
}

// ParseInfoPlist reads Contents/Info.plist from an app bundle.
func ParseInfoPlist(appPath string) (BundleInfo, error) {
	return parseInfoPlist(appPath, nil)
}

func parseInfoPlist(appPath string, sess *ArchiveSession) (BundleInfo, error) {
	if sess == nil && IsRemote(appPath) {
		sess = NewArchiveSession()
		defer sess.Close()
	}
	if sess != nil {
		resolved, err := sess.Resolve(appPath)
		if err != nil {
			return BundleInfo{}, err
		}
		appPath = resolved
	}
	if image, inner, ok := SplitXIP(appPath); ok {
		return parseXIPInfoPlist(image, inner, sess)
	}
	if image, inner, ok := SplitAEA(appPath); ok {
		return parseAEAInfoPlist(image, inner, sess)
	}
	if resolved, err := resolveAppSourceSession(appPath, sess); err != nil {
		return BundleInfo{}, err
	} else {
		appPath = resolved
	}
	if image, inner, ok := SplitDMG(appPath); ok {
		return parseDMGInfoPlist(image, inner, sess)
	}
	info, err := readInfoPlist(filepath.Join(appPath, "Contents", "Info.plist"))
	if errors.Is(err, os.ErrNotExist) {
		return info, fmt.Errorf("Info.plist not found in %s (is this a valid .app bundle?)", appPath)
	}
	if err == nil && info.Identifier == "" {
		err = errors.New("CFBundleIdentifier not found in Info.plist")
	}
	return info, err
}

// PackageVersion derives a package version from CFBundleShortVersionString
// the way pkgbuild --component does: the leading digits and dots, as three
// numeric components. A missing value gives "0".
func PackageVersion(shortVersion string) string {
	if shortVersion == "" {
		return "0"
	}
	if end := strings.IndexFunc(shortVersion, func(r rune) bool {
		return r != '.' && (r < '0' || r > '9')
	}); end >= 0 {
		shortVersion = shortVersion[:end]
	}
	var n [3]uint64
	for i, part := range strings.SplitN(shortVersion, ".", 4) {
		if i < len(n) {
			n[i], _ = strconv.ParseUint(part, 10, 64)
		}
	}
	return fmt.Sprintf("%d.%d.%d", n[0], n[1], n[2])
}

func parseXIPInfoPlist(archive, inner string, sess *ArchiveSession) (BundleInfo, error) {
	var (
		x   *XIP
		err error
	)
	if sess != nil {
		x, err = sess.xips.archive(archive)
	} else {
		x, err = OpenXIP(archive)
		if err == nil {
			defer x.Close()
		}
	}
	if err != nil {
		return BundleInfo{}, err
	}
	if inner == "" {
		apps, err := x.Apps()
		if err != nil {
			return BundleInfo{}, err
		}
		switch len(apps) {
		case 1:
			inner = strings.TrimPrefix(apps[0], "/")
		case 0:
			return BundleInfo{}, fmt.Errorf("%s: no .app bundle found", archive)
		default:
			return BundleInfo{}, fmt.Errorf("%s contains several apps: %s", archive, strings.Join(apps, ", "))
		}
	}
	plist := path.Join("/"+strings.TrimPrefix(inner, "/"), "Contents", "Info.plist")
	data, err := x.ReadFile(plist)
	if err != nil {
		return BundleInfo{}, fmt.Errorf("Info.plist not found in %s (is this a valid .app bundle?)", archive+":"+inner)
	}
	return parseInfoPlistBytes(plist, data)
}

func parseAEAInfoPlist(archive, inner string, sess *ArchiveSession) (BundleInfo, error) {
	var (
		a   *AEA
		err error
	)
	if sess != nil {
		a, err = sess.aeas.archive(archive)
	} else {
		a, err = OpenAEA(archive)
		if err == nil {
			defer a.Close()
		}
	}
	if err != nil {
		return BundleInfo{}, err
	}
	if inner == "" {
		apps, err := a.Apps()
		if err != nil {
			return BundleInfo{}, err
		}
		switch len(apps) {
		case 1:
			inner = strings.TrimPrefix(apps[0], "/")
		case 0:
			return BundleInfo{}, fmt.Errorf("%s: no .app bundle found", archive)
		default:
			return BundleInfo{}, fmt.Errorf("%s contains several apps: %s", archive, strings.Join(apps, ", "))
		}
	}
	plist := path.Join("/"+strings.TrimPrefix(inner, "/"), "Contents", "Info.plist")
	data, err := a.ReadFile(plist)
	if err != nil {
		return BundleInfo{}, fmt.Errorf("Info.plist not found in %s (is this a valid .app bundle?)", archive+":"+inner)
	}
	return parseInfoPlistBytes(plist, data)
}

func parseDMGInfoPlist(image, inner string, sess *ArchiveSession) (BundleInfo, error) {
	cache := newDMGCache()
	if sess != nil {
		cache = sess.dmgs
	} else {
		defer cache.close()
	}
	vol, err := cache.volume(image)
	if err != nil {
		return BundleInfo{}, err
	}
	if inner == "" {
		return BundleInfo{}, fmt.Errorf("%s: no app path", image)
	}
	plist := path.Join("/"+strings.TrimPrefix(inner, "/"), "Contents", "Info.plist")
	data, err := vol.ReadFile(plist)
	if err != nil {
		return BundleInfo{}, fmt.Errorf("Info.plist not found in %s (is this a valid .app bundle?)", image+":"+inner)
	}
	return parseInfoPlistBytes(plist, data)
}

func readInfoPlist(path string) (BundleInfo, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return BundleInfo{}, err
	}
	return parseInfoPlistBytes(path, data)
}

// ParseInfoPlistBytes reads bundle metadata from Info.plist contents.
func ParseInfoPlistBytes(data []byte) (BundleInfo, error) {
	return parseInfoPlistBytes("Info.plist", data)
}

func parseInfoPlistBytes(path string, data []byte) (BundleInfo, error) {
	var err error
	var values map[string]string
	if bytes.HasPrefix(data, []byte("bplist")) {
		values, err = binaryPlistStrings(data)
	} else {
		values, err = xmlPlistStrings(data)
	}
	if err != nil {
		return BundleInfo{}, fmt.Errorf("%s: %w", path, err)
	}
	return BundleInfo{
		Identifier:   values["CFBundleIdentifier"],
		ShortVersion: values["CFBundleShortVersionString"],
		Version:      values["CFBundleVersion"],
	}, nil
}

// xmlPlistStrings returns the string values of the top-level dictionary.
func xmlPlistStrings(data []byte) (map[string]string, error) {
	d := xml.NewDecoder(bytes.NewReader(data))
	next := func() (xml.StartElement, error) {
		for {
			tok, err := d.Token()
			if err != nil {
				return xml.StartElement{}, err
			}
			switch t := tok.(type) {
			case xml.StartElement:
				return t, nil
			case xml.EndElement:
				return xml.StartElement{}, io.EOF
			}
		}
	}
	for _, want := range []string{"plist", "dict"} {
		start, err := next()
		if err != nil || start.Name.Local != want {
			return nil, fmt.Errorf("invalid XML property list: expected <%s>", want)
		}
	}
	values := make(map[string]string)
	for {
		start, err := next()
		if err == io.EOF {
			return values, nil
		}
		if err != nil {
			return nil, fmt.Errorf("invalid XML property list: %w", err)
		}
		var key string
		if start.Name.Local != "key" || d.DecodeElement(&key, &start) != nil {
			return nil, errors.New("invalid XML property list: expected <key>")
		}
		value, err := next()
		if err != nil {
			return nil, fmt.Errorf("invalid XML property list: no value for %q", key)
		}
		if value.Name.Local == "string" {
			var s string
			if err := d.DecodeElement(&s, &value); err != nil {
				return nil, err
			}
			values[key] = s
		} else if err := d.Skip(); err != nil {
			return nil, err
		}
	}
}

// binaryPlistStrings returns the string values of a bplist00 top-level
// dictionary. Other value types are ignored.
func binaryPlistStrings(data []byte) (map[string]string, error) {
	invalid := errors.New("invalid binary property list")
	if len(data) < 40 || string(data[:8]) != "bplist00" {
		return nil, invalid
	}
	trailer := data[len(data)-32:]
	offsetSize, refSize := int(trailer[6]), int(trailer[7])
	count := binary.BigEndian.Uint64(trailer[8:])
	top := binary.BigEndian.Uint64(trailer[16:])
	table := binary.BigEndian.Uint64(trailer[24:])
	if offsetSize < 1 || offsetSize > 8 || refSize < 1 || refSize > 8 || top >= count ||
		table > uint64(len(data)) || count > (uint64(len(data))-table)/uint64(offsetSize) {
		return nil, invalid
	}
	readUint := func(b []byte) uint64 {
		var n uint64
		for _, c := range b {
			n = n<<8 | uint64(c)
		}
		return n
	}
	offset := func(ref uint64) (int, bool) {
		if ref >= count {
			return 0, false
		}
		at := table + ref*uint64(offsetSize)
		off := readUint(data[at : at+uint64(offsetSize)])
		return int(off), off < table
	}
	// header returns the object type, element count and start of its content.
	header := func(ref uint64) (byte, int, int, bool) {
		off, ok := offset(ref)
		if !ok {
			return 0, 0, 0, false
		}
		marker := data[off]
		kind, n, pos := marker>>4, int(marker&0xF), off+1
		if n == 0xF {
			if pos >= len(data) || data[pos]>>4 != 1 {
				return 0, 0, 0, false
			}
			size := 1 << (data[pos] & 0xF)
			if size > 8 || pos+1+size > len(data) {
				return 0, 0, 0, false
			}
			n, pos = int(readUint(data[pos+1:pos+1+size])), pos+1+size
		}
		return kind, n, pos, n >= 0 && n <= len(data)
	}
	str := func(ref uint64) (string, bool) {
		kind, n, pos, ok := header(ref)
		switch {
		case !ok:
		case kind == 0x5 && pos+n <= len(data):
			return string(data[pos : pos+n]), true
		case kind == 0x6 && pos+2*n <= len(data):
			units := make([]uint16, n)
			for i := range units {
				units[i] = binary.BigEndian.Uint16(data[pos+2*i:])
			}
			return string(utf16.Decode(units)), true
		}
		return "", false
	}
	kind, n, pos, ok := header(top)
	if !ok || kind != 0xD || pos+2*n*refSize > len(data) {
		return nil, invalid
	}
	values := make(map[string]string)
	for i := range n {
		k := readUint(data[pos+i*refSize : pos+(i+1)*refSize])
		v := readUint(data[pos+(n+i)*refSize : pos+(n+i+1)*refSize])
		key, ok := str(k)
		if !ok {
			return nil, invalid
		}
		if value, ok := str(v); ok {
			values[key] = value
		}
	}
	return values, nil
}
