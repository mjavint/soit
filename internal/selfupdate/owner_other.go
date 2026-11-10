//go:build !linux && !darwin

package selfupdate

import "os"

func preserveOwner(string, os.FileInfo) error { return nil }
