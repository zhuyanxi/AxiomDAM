package blobstore

import (
	"errors"

	"golang.org/x/sys/unix"
)

type Capacity struct {
	TotalBytes     uint64  `json:"total_bytes"`
	AvailableBytes uint64  `json:"available_bytes"`
	UsedPercent    float64 `json:"used_percent"`
	AvailableFiles uint64  `json:"available_inodes"`
	State          string  `json:"state"`
}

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

func (capacity Capacity) Classify(minimumFree uint64, uploadLimit uint64, warningPercent int) Capacity {
	capacity.State = "ok"
	if capacity.UsedPercent >= float64(warningPercent) {
		capacity.State = "warning"
	}
	if capacity.AvailableBytes < minimumFree+4*uploadLimit || capacity.AvailableFiles < 1024 {
		capacity.State = "critical"
	}
	return capacity
}
