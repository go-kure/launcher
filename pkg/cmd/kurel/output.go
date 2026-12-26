package kurel

import (
	"io/fs"
	"os"
	"path/filepath"

	"github.com/go-kure/launcher/pkg/errors"
)

// maxLinks bounds the symbolic links followed from the path of -f.
const maxLinks = 40

// outputTarget is the file that -f names, with symbolic links followed. It
// refuses a path the build must not or cannot write: one that is no regular
// file, one of the files the build reads, and one inside the package.
//
// The invoking operator passed path on their own command line, so where it
// leads is theirs to choose; what is refused here is what would change the
// input of this build or of the next one.
func outputTarget(path, packageDir string, values []string, profile string) (string, error) {
	if path == "" {
		return "", errors.New("--output-file (-f) needs a file path")
	}
	info, err := os.Stat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return "", errors.Wrapf(err, "writing %q", path)
	case !info.Mode().IsRegular():
		return "", errors.Errorf("--output-file %q is not a regular file", path)
	default:
		for _, value := range values {
			if isFile(value, info) {
				return "", errors.Errorf("--output-file %q is the --values file", path)
			}
		}
		if profile != "" && isFile(profile, info) {
			return "", errors.Errorf("--output-file %q is the --profile file", path)
		}
	}

	target, err := followLinks(path)
	if err != nil {
		return "", errors.Wrapf(err, "writing %q", path)
	}
	inside, err := within(filepath.Dir(target), packageDir)
	if err != nil {
		return "", errors.Wrapf(err, "writing %q", path)
	}
	if inside {
		return "", errors.Errorf("--output-file %q is inside the package %q: the next build would read it", path, packageDir)
	}
	return target, nil
}

// isFile reports whether path is the file info describes. A path that cannot be
// read is not: reading it fails the build on its own.
func isFile(path string, info fs.FileInfo) bool {
	other, err := os.Stat(path)
	return err == nil && os.SameFile(info, other)
}

// followLinks is the file that writing to path writes: path with every symbolic
// link followed, one that leads to no file included. The directory of the
// result exists.
func followLinks(path string) (string, error) {
	for range maxLinks {
		// filepath.Split does not clean, so ".." is resolved after the links
		// before it, as the system resolves it.
		dir, base := filepath.Split(path)
		if dir == "" {
			dir = "."
		}
		resolved, err := filepath.EvalSymlinks(dir)
		if errors.Is(err, fs.ErrNotExist) {
			return "", errors.Errorf("directory %q does not exist", filepath.Clean(dir))
		}
		if err != nil {
			return "", err
		}
		target := filepath.Join(resolved, base)
		info, err := os.Lstat(target)
		if errors.Is(err, fs.ErrNotExist) {
			return target, nil
		}
		if err != nil {
			return "", err
		}
		if info.Mode()&fs.ModeSymlink == 0 {
			return target, nil
		}
		link, err := os.Readlink(target)
		if err != nil {
			return "", err
		}
		if !filepath.IsAbs(link) {
			link = resolved + string(filepath.Separator) + link
		}
		path = link
	}
	return "", errors.New("too many levels of symbolic links")
}

// within reports whether dir is root or is below it, whatever path leads to
// either.
func within(dir, root string) (bool, error) {
	rootInfo, err := os.Stat(root)
	if err != nil {
		return false, err
	}
	// The parents of dir are walked, so it has to be absolute and free of links.
	if !filepath.IsAbs(dir) {
		wd, err := os.Getwd()
		if err != nil {
			return false, err
		}
		wd, err = filepath.EvalSymlinks(wd)
		if err != nil {
			return false, err
		}
		dir = filepath.Join(wd, dir)
	}
	for {
		info, err := os.Stat(dir)
		if err != nil {
			return false, err
		}
		if os.SameFile(info, rootInfo) {
			return true, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false, nil
		}
		dir = parent
	}
}

// writeOutputFile replaces target with data in one step, so that a write that
// fails leaves the old file whole. A new file is owner-only, since the
// manifests can carry Secret values; an existing file keeps its permissions.
func writeOutputFile(target string, data []byte) (err error) {
	mode := fs.FileMode(0o600)
	info, err := os.Stat(target)
	switch {
	case err == nil:
		mode = info.Mode().Perm()
	case !errors.Is(err, fs.ErrNotExist):
		return err
	}

	f, err := os.CreateTemp(filepath.Dir(target), ".kurel-*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = f.Close()
			_ = os.Remove(f.Name())
		}
	}()
	if _, err = f.Write(data); err != nil {
		return err
	}
	if err = f.Chmod(mode); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), target)
}
