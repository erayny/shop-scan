//go:build !windows

package main

// The desktop window uses Microsoft Edge WebView2, which only exists on Windows.
func runDesktop(url string) bool { return false }

func messageBox(title, text string) {}

func startLog() string { return "" }
