//go:build !darwin && !windows && !linux

package rd

func ListDisplays(dir string) []Display { return nil }
