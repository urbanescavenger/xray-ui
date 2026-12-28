//go:build !linux

package common

// RaiseNofile is a no-op on platforms without RLIMIT_NOFILE handling here.
func RaiseNofile() (soft uint64, hard uint64, err error) {
	return 0, 0, nil
}
