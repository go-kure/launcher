//go:build unix

package kurel

import (
	"os"
	"syscall"

	"github.com/go-kure/launcher/pkg/errors"
)

// keepOwner gives file the owner and group of the file that info describes, and
// fails where the caller may not.
func keepOwner(file *os.File, info os.FileInfo) error {
	want, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}
	created, err := file.Stat()
	if err != nil {
		return err
	}
	if have, ok := created.Sys().(*syscall.Stat_t); ok && have.Uid == want.Uid && have.Gid == want.Gid {
		return nil
	}
	if err := file.Chown(int(want.Uid), int(want.Gid)); err != nil {
		return errors.Wrap(err, "the new file could not be given the owner and group of the old one")
	}
	return nil
}
