//go:build !linux

package github

import "os"

// moveNoReplace renames tmp to dest and fails with ErrFolderExists when dest exists. Outside Linux
// there is no portable no-replace rename, so a folder created between the check and the rename
// is the residual race: on Windows the rename then fails, on macOS it replaces only an empty
// folder.
func moveNoReplace(tmp, dest string) error {
	if _, err := os.Lstat(dest); err == nil {
		return ErrFolderExists
	}
	return os.Rename(tmp, dest)
}
