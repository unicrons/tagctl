//go:build !unix

package cli

import "io/fs"

// ownedByCurrentUser cannot read an owner from fs.FileInfo here; every file counts.
func ownedByCurrentUser(fs.FileInfo) bool { return true }
