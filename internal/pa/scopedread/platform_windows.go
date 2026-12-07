//go:build windows

package scopedread

import (
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/windows"
)

const readFlags = os.O_RDONLY

func localVolume(_ *os.File, path string) error { return pathVolume(path) }

func pathVolume(path string) error {
	volume := filepath.VolumeName(path)
	if len(volume) != 2 || volume[1] != ':' {
		return ErrScope
	}
	root, err := windows.UTF16PtrFromString(volume + "\\")
	if err != nil {
		return ErrScope
	}
	switch windows.GetDriveType(root) {
	case windows.DRIVE_FIXED, windows.DRIVE_REMOVABLE, windows.DRIVE_RAMDISK:
		return nil
	default:
		return ErrScope
	}
}

func fileIdentity(f *os.File) (uint64, uint64, error) {
	var st syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(syscall.Handle(f.Fd()), &st); err != nil ||
		st.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return 0, 0, ErrScope
	}
	return uint64(st.VolumeSerialNumber), uint64(st.NumberOfLinks), nil
}
