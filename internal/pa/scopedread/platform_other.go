//go:build !linux && !darwin && !windows

package scopedread

import "os"

const readFlags = os.O_RDONLY

func pathVolume(string) error { return ErrScope }
func localVolume(*os.File, string) error { return ErrScope }
func fileIdentity(*os.File) (uint64, uint64, error) { return 0, 0, ErrScope }
