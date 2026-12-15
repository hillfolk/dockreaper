package docker

import "strings"

// ActivitySample summarizes CPU utilization and cumulative I/O counters from
// a single ContainerStats snapshot.
type ActivitySample struct {
	CPUPercent   float64
	NetworkBytes uint64
	BlockIOBytes uint64
}

// CalculateActivity computes CPU usage percentage and cumulative network/block
// I/O byte counters from a Docker container stats snapshot.
func CalculateActivity(stats *ContainerStats) ActivitySample {
	if stats == nil {
		return ActivitySample{}
	}

	var sample ActivitySample
	sample.CPUPercent = calculateCPUPercent(stats)

	for _, net := range stats.Networks {
		sample.NetworkBytes += net.RxBytes + net.TxBytes
	}

	for _, entry := range stats.BlkioStats.IoServiceBytesRecursive {
		switch strings.ToLower(entry.Op) {
		case "read", "write":
			sample.BlockIOBytes += entry.Value
		}
	}

	return sample
}

func calculateCPUPercent(stats *ContainerStats) float64 {
	curCPU := stats.CPUStats.CPUUsage.TotalUsage
	preCPU := stats.PreCPUStats.CPUUsage.TotalUsage
	curSys := stats.CPUStats.SystemUsage
	preSys := stats.PreCPUStats.SystemUsage

	if curCPU <= preCPU || curSys <= preSys {
		return 0
	}

	cpuDelta := float64(curCPU - preCPU)
	sysDelta := float64(curSys - preSys)

	onlineCPUs := float64(stats.CPUStats.OnlineCPUs)
	if onlineCPUs == 0 {
		onlineCPUs = float64(len(stats.CPUStats.CPUUsage.PercpuUsage))
	}
	if onlineCPUs == 0 {
		onlineCPUs = 1
	}

	return (cpuDelta / sysDelta) * onlineCPUs * 100.0
}
