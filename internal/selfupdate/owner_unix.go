//go:build linux || darwin

package selfupdate

import (
	"os"
	"syscall"
)

func preserveOwner(path string, info os.FileInfo) error {
	if os.Geteuid() != 0 {
		return nil
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}
	return os.Chown(path, int(stat.Uid), int(stat.Gid))
}
