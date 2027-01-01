//go:build unix

package kurel

import (
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
)

// A file of another of the user's groups keeps that group.
func TestProfileTuneKeepsTheGroup(t *testing.T) {
	groups, err := os.Getgroups()
	if err != nil {
		t.Fatal(err)
	}
	other := slices.IndexFunc(groups, func(gid int) bool { return gid != os.Getegid() })
	if other < 0 {
		t.Skip("the user is in one group only")
	}
	path := filepath.Join(t.TempDir(), "platform.yaml")
	if err := os.WriteFile(path, []byte("a: 1\n"), 0o660); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(path, -1, groups[other]); err != nil {
		t.Skipf("the file cannot be given to group %d: %v", groups[other], err)
	}

	if err := replaceFile(path, path, []byte("a: 1\n"), []byte("a: 2\n")); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Sys().(*syscall.Stat_t).Gid; int(got) != groups[other] {
		t.Errorf("group = %d, want %d", got, groups[other])
	}
}

// ownedBy is a file that is said to belong to uid.
type ownedBy struct {
	os.FileInfo
	uid uint32
}

func (o ownedBy) Sys() any {
	stat := *o.FileInfo.Sys().(*syscall.Stat_t)
	stat.Uid = o.uid
	return &stat
}

// A file that cannot keep its owner is not written.
func TestProfileTuneRefusesToChangeTheOwner(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root may give a file away")
	}
	file, err := os.CreateTemp(t.TempDir(), "platform")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if err := keepOwner(file, ownedBy{info, uint32(os.Geteuid()) + 1}); err == nil {
		t.Error("another owner was accepted")
	}
}
