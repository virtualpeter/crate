package pkg

import (
	"fmt"
	"strconv"
	"strings"
)

const maxODCOwner = 0o777777

var ownerUsers = map[string]uint32{
	"root": 0,
}

var ownerGroups = map[string]uint32{
	"root":  0,
	"wheel": 0,
	"admin": 80,
	"staff": 20,
}

// ParseOwner reads user:group as names or numbers. Built-in names are root,
// wheel, admin and staff, so a Linux build does not need the Mac group
// database. An empty string is root:wheel.
func ParseOwner(s string) (uid, gid uint32, err error) {
	if s == "" {
		return 0, 0, nil
	}
	user, group, ok := strings.Cut(s, ":")
	if !ok || user == "" || group == "" || strings.Contains(group, ":") {
		return 0, 0, fmt.Errorf("owner %q must be user:group", s)
	}
	uid, err = parseOwnerID(user, ownerUsers, "user")
	if err != nil {
		return 0, 0, fmt.Errorf("owner %q: %w", s, err)
	}
	gid, err = parseOwnerID(group, ownerGroups, "group")
	if err != nil {
		return 0, 0, fmt.Errorf("owner %q: %w", s, err)
	}
	return uid, gid, nil
}

func parseOwnerID(s string, names map[string]uint32, kind string) (uint32, error) {
	if id, ok := names[s]; ok {
		return id, nil
	}
	n, err := strconv.ParseUint(s, 10, 32)
	if err != nil {
		return 0, fmt.Errorf("unknown %s %q", kind, s)
	}
	if n > maxODCOwner {
		return 0, fmt.Errorf("%s %s exceeds the odc limit of %d", kind, s, maxODCOwner)
	}
	return uint32(n), nil
}

// ParseMode reads a three- or four-digit octal permission, including setuid,
// setgid and sticky bits.
func ParseMode(s string) (uint32, error) {
	if len(s) < 3 || len(s) > 4 {
		return 0, fmt.Errorf("mode %q must be three or four octal digits", s)
	}
	n, err := strconv.ParseUint(s, 8, 32)
	if err != nil || n > 0o7777 {
		return 0, fmt.Errorf("mode %q must be three or four octal digits", s)
	}
	return uint32(n), nil
}
