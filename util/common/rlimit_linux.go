//go:build linux

package common

import (
	"os"
	"strconv"
	"strings"
	"syscall"
)

// nofileTarget is the descriptor limit the panel tries to reach. Linux caps a
// single process at /proc/sys/fs/nr_open (usually 1048576), so this is the
// practical maximum.
const nofileTarget uint64 = 1048576

// RaiseNofile raises the RLIMIT_NOFILE of the current process. The panel starts
// xray/sing-box as child processes, so they inherit the result and are no
// longer stuck at a small default such as 4096.
//
// It never lowers an existing larger limit. Raising the hard limit requires
// CAP_SYS_RESOURCE; when that is not allowed, it falls back to raising only the
// soft limit up to the current hard limit, and returns the error so the caller
// can log it.
func RaiseNofile() (soft uint64, hard uint64, err error) {
	var lim syscall.Rlimit
	if err = syscall.Getrlimit(syscall.RLIMIT_NOFILE, &lim); err != nil {
		return 0, 0, err
	}
	original := lim

	target := nofileTarget
	if nrOpen := readNrOpen(); nrOpen > 0 && nrOpen < target {
		target = nrOpen
	}
	if lim.Cur < target {
		lim.Cur = target
	}
	if lim.Max < target {
		lim.Max = target
	}
	if err = syscall.Setrlimit(syscall.RLIMIT_NOFILE, &lim); err == nil {
		return lim.Cur, lim.Max, nil
	}

	// Raising the hard limit was refused (typically a restricted container).
	// Any process may still raise its soft limit up to the hard limit.
	lim = original
	if lim.Cur < lim.Max {
		lim.Cur = lim.Max
		if setErr := syscall.Setrlimit(syscall.RLIMIT_NOFILE, &lim); setErr == nil {
			return lim.Cur, lim.Max, err
		}
	}
	return original.Cur, original.Max, err
}

func readNrOpen() uint64 {
	data, err := os.ReadFile("/proc/sys/fs/nr_open")
	if err != nil {
		return 0
	}
	value, err := strconv.ParseUint(strings.TrimSpace(string(data)), 10, 64)
	if err != nil {
		return 0
	}
	return value
}
