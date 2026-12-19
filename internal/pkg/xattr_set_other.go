//go:build !darwin && !linux

package pkg

import "errors"

func setXattrForTest(string, string, []byte) error {
	return errors.New("xattrs are not supported")
}
