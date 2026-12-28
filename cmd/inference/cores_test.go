package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestUsableCores(t *testing.T) {
	t.Parallel()
	all := runtime.GOMAXPROCS(0)
	for _, tc := range []struct {
		name  string
		files map[string]string
		want  int
	}{
		{name: "no cgroup files", want: all},
		{name: "no limit", files: map[string]string{"cpu.max": "max 100000\n"}, want: all},
		{name: "half a core", files: map[string]string{"cpu.max": "50000 100000\n"}, want: 1},
		{name: "one and a half", files: map[string]string{"cpu.max": "150000 100000\n"}, want: min(2, all)},
		{name: "more than there are", files: map[string]string{"cpu.max": "99900000 100000\n"}, want: all},
		{name: "version 1", files: map[string]string{"cpu/cpu.cfs_quota_us": "100000\n", "cpu/cpu.cfs_period_us": "100000\n"}, want: 1},
		{name: "version 1 without a limit", files: map[string]string{"cpu/cpu.cfs_quota_us": "-1\n", "cpu/cpu.cfs_period_us": "100000\n"}, want: all},
		{name: "unreadable text", files: map[string]string{"cpu.max": "some text here\n"}, want: all},
	} {
		root := t.TempDir()
		for name, text := range tc.files {
			path := filepath.Join(root, name)
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if got := usableCores(root); got != tc.want {
			t.Errorf("%s: %d cores, want %d", tc.name, got, tc.want)
		}
	}
}
