//go:build linux

package scopedread

import (
	"os"

	"golang.org/x/sys/unix"
)

const readFlags = os.O_RDONLY | unix.O_NOFOLLOW | unix.O_NONBLOCK

func pathVolume(string) error { return nil }

func localVolume(f *os.File, _ string) error {
	var st unix.Statfs_t
	if err := unix.Fstatfs(int(f.Fd()), &st); err != nil {
		return ErrScope
	}
	switch uint32(st.Type) {
	case 0xef53, 0x9123683e, 0x58465342, 0x794c7630, 0x01021994, 0x2fc12fc1, 0xf2f52010:
		// ext, btrfs, XFS, overlay, tmpfs, ZFS and F2FS respectively.
		return nil
	default:
		return ErrScope
	}
}

func fileIdentity(f *os.File) (uint64, uint64, error) {
	var st unix.Statx_t
	const mask = unix.STATX_MNT_ID | unix.STATX_NLINK
	if err := unix.Statx(int(f.Fd()), "", unix.AT_EMPTY_PATH|unix.AT_STATX_DONT_SYNC, mask, &st); err != nil ||
		st.Mask&mask != mask || st.Mnt_id == 0 {
		return 0, 0, ErrScope
	}
	return st.Mnt_id, uint64(st.Nlink), nil
}
