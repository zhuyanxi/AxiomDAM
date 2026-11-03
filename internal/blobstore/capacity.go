package blobstore

type Capacity struct {
	TotalBytes     uint64  `json:"total_bytes"`
	AvailableBytes uint64  `json:"available_bytes"`
	UsedPercent    float64 `json:"used_percent"`
	AvailableFiles uint64  `json:"available_inodes"`
	State          string  `json:"state"`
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
