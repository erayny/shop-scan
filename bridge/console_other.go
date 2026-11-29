//go:build !windows

package main

import "os"

func enableVT() {
	if fi, err := os.Stdout.Stat(); err == nil && fi.Mode()&os.ModeCharDevice == 0 {
		useColor = false
	}
}
