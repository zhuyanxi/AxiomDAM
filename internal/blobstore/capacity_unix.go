//go:build darwin || dragonfly || freebsd || linux || netbsd || openbsd

package blobstore

import (
	"errors"

	"golang.org/x/sys/unix"
)

func (storage *Store) Capacity() (Capacity, error) {
	var statistics unix.Statfs_t
	if err := unix.Statfs(storage.root, &statistics); err != nil {
		return Capacity{}, err
	}
	total := statistics.Blocks * uint64(statistics.Bsize)
	available := statistics.Bavail * uint64(statistics.Bsize)
	if total == 0 {
		return Capacity{}, errors.New("filesystem capacity is unavailable")
	}
	return Capacity{TotalBytes: total, AvailableBytes: available,
		UsedPercent: 100 * (1 - float64(available)/float64(total)), AvailableFiles: statistics.Ffree}, nil
}
