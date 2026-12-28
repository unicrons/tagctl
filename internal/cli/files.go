package cli

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// createReport creates an output file readable only by the current user:
// scan reports and plans carry every tag value and ARN of the account. A file
// already at the path is removed first and the new one created exclusively,
// so a symlink planted there is not followed (the link goes, its target is
// untouched) and a file planted with looser permissions does not keep them.
// If something takes the path in between, the create fails instead.
func createReport(path string) (*os.File, error) {
	path = filepath.Clean(path)
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	// #nosec G304 -- the output path is derived from the user's own output directory.
	return os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
}

// writePrivateFile writes data to a new file at path, as createReport does.
func writePrivateFile(path string, data []byte) error {
	file, err := createReport(path)
	if err != nil {
		return err
	}
	if _, err = file.Write(data); err != nil {
		_ = file.Close()
		return err
	}
	return file.Close()
}

// pickable reports whether a file found in an output directory may be picked
// as the latest scan or plan: a regular file, not a symlink, owned by the
// current user where the system records owners. Someone who can only drop
// files in a shared output directory then cannot have tagctl apply theirs.
func pickable(entry fs.DirEntry) (fs.FileInfo, bool) {
	if !entry.Type().IsRegular() {
		return nil, false
	}
	info, err := entry.Info()
	if err != nil || !info.Mode().IsRegular() {
		return nil, false
	}
	return info, ownedByCurrentUser(info)
}
