//go:build windows

package blobstore

import (
	"errors"
	"math"

	"golang.org/x/sys/windows"
)

func (storage *Store) Capacity() (Capacity, error) {
	path, err := windows.UTF16PtrFromString(storage.root)
	if err != nil {
		return Capacity{}, err
	}
	var available, total, free uint64
	if err := windows.GetDiskFreeSpaceEx(path, &available, &total, &free); err != nil {
		return Capacity{}, err
	}
	if total == 0 {
		return Capacity{}, errors.New("filesystem capacity is unavailable")
	}
	return Capacity{TotalBytes: total, AvailableBytes: available,
		UsedPercent: 100 * (1 - float64(available)/float64(total)), AvailableFiles: math.MaxUint64}, nil
}
