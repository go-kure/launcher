//go:build !unix

package kurel

import "os"

// keepOwner does nothing where a file has no owner and group of this kind.
func keepOwner(*os.File, os.FileInfo) error { return nil }
