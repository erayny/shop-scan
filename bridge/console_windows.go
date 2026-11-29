//go:build windows

package main

import (
	"syscall"
	"unsafe"
)

// enableVT switches the Windows console to understand ANSI colours and UTF-8.
func enableVT() {
	k := syscall.NewLazyDLL("kernel32.dll")
	getMode, setMode := k.NewProc("GetConsoleMode"), k.NewProc("SetConsoleMode")
	k.NewProc("SetConsoleOutputCP").Call(65001)
	for _, h := range []syscall.Handle{syscall.Stdout, syscall.Stderr} {
		var mode uint32
		if r, _, _ := getMode.Call(uintptr(h), uintptr(unsafe.Pointer(&mode))); r == 0 {
			useColor = false // not a console (redirected to a file)
			continue
		}
		if r, _, _ := setMode.Call(uintptr(h), uintptr(mode|0x0004)); r == 0 { // ENABLE_VIRTUAL_TERMINAL_PROCESSING
			useColor = false
		}
	}
}
