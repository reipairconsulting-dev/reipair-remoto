//go:build !windows

package main

import "time"

func cpuProcesso() time.Duration { return 0 }
