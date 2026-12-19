//go:build !darwin && !linux

package pkg

func listXattr(string) ([]string, error) { return nil, nil }

func getXattr(string, string) ([]byte, error) { return nil, nil }

func keepXattr(string) bool { return false }
