//go:build darwin

package scopedread

import (
	"os"

	"golang.org/x/sys/unix"
)

const readFlags = os.O_RDONLY | unix.O_NOFOLLOW | unix.O_NONBLOCK

func pathVolume(string) error { return nil }

func localVolume(f *os.File, _ string) error {
	var st unix.Statfs_t
	if err := unix.Fstatfs(int(f.Fd()), &st); err != nil || st.Flags&unix.MNT_LOCAL == 0 {
		return ErrScope
	}
	return nil
}

func fileIdentity(f *os.File) (uint64, uint64, error) {
	var fs unix.Statfs_t
	var st unix.Stat_t
	if err := unix.Fstatfs(int(f.Fd()), &fs); err != nil || fs.Flags&unix.MNT_LOCAL == 0 {
		return 0, 0, ErrScope
	}
	if err := unix.Fstat(int(f.Fd()), &st); err != nil {
		return 0, 0, ErrScope
	}
	return uint64(uint32(st.Dev)), uint64(st.Nlink), nil
}
