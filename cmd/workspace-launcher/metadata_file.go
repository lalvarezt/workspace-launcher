package main

import (
	"os"

	"golang.org/x/sys/unix"
)

// Metadata is read synchronously. Wrap a blocking descriptor directly so Go
// skips poller setup for the regular files and directories used by scans.
func openMetadataFile(path string) (*os.File, error) {
	for {
		fd, err := unix.Open(path, unix.O_RDONLY|unix.O_CLOEXEC, 0)
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return nil, &os.PathError{Op: "open", Path: path, Err: err}
		}
		return os.NewFile(uintptr(fd), path), nil
	}
}
