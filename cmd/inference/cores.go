package main

import (
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

const cgroupRoot = "/sys/fs/cgroup"

// usableCores is how many cores this process may use.
// Go never reports fewer than two cores for a container CPU limit, so the limit itself is read too.
func usableCores(root string) int {
	cores := runtime.GOMAXPROCS(0)
	if limit, ok := cgroupCPULimit(root); ok {
		cores = min(cores, max(int(math.Ceil(limit)), 1))
	}
	return cores
}

// cgroupCPULimit is the CPU limit of this container in cores. The boolean is false when there is none.
func cgroupCPULimit(root string) (float64, bool) {
	if fields := strings.Fields(readText(filepath.Join(root, "cpu.max"))); len(fields) == 2 {
		return cpuQuota(fields[0], fields[1])
	}
	quota := strings.TrimSpace(readText(filepath.Join(root, "cpu", "cpu.cfs_quota_us")))
	period := strings.TrimSpace(readText(filepath.Join(root, "cpu", "cpu.cfs_period_us")))
	return cpuQuota(quota, period)
}

// cpuQuota divides the CPU time by the period it is given for. No limit is "max" or a negative quota.
func cpuQuota(quota, period string) (float64, bool) {
	used, err := strconv.ParseInt(quota, 10, 64)
	if err != nil || used <= 0 {
		return 0, false
	}
	per, err := strconv.ParseInt(period, 10, 64)
	if err != nil || per <= 0 {
		return 0, false
	}
	return float64(used) / float64(per), true
}

func readText(path string) string {
	data, err := os.ReadFile(path) // #nosec G304 -- fixed file names in the cgroup file system
	if err != nil {
		return ""
	}
	return string(data)
}
