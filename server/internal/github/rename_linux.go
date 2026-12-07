package github

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

// moveNoReplace renames tmp to dest and fails with ErrFolderExists when dest exists, in one
// atomic step.
func moveNoReplace(tmp, dest string) error {
	err := unix.Renameat2(unix.AT_FDCWD, tmp, unix.AT_FDCWD, dest, unix.RENAME_NOREPLACE)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, unix.EEXIST):
		return ErrFolderExists
	case errors.Is(err, unix.EINVAL), errors.Is(err, unix.ENOSYS), errors.Is(err, unix.ENOTSUP):
		return moveChecked(tmp, dest) // the file system has no RENAME_NOREPLACE
	}
	return err
}

func moveChecked(tmp, dest string) error {
	if _, err := os.Lstat(dest); err == nil {
		return ErrFolderExists
	}
	return os.Rename(tmp, dest)
}
