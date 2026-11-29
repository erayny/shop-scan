//go:build windows

package main

import (
	_ "embed"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"

	webview2 "github.com/jchv/go-webview2"
)

//go:embed icons/icon-16.png
var icon16 []byte

//go:embed icons/icon-32.png
var icon32 []byte

//go:embed icons/icon-48.png
var icon48 []byte

var (
	user32                  = syscall.NewLazyDLL("user32.dll")
	procCreateIconFromResEx = user32.NewProc("CreateIconFromResourceEx")
	procSendMessageW        = user32.NewProc("SendMessageW")
	procMessageBoxW         = user32.NewProc("MessageBoxW")
)

const (
	wmSetIcon = 0x0080
	iconSmall = 0
	iconBig   = 1
)

// iconFrom turns PNG bytes into a Windows icon (Vista and later accept PNG icon data).
func iconFrom(png []byte, size int) uintptr {
	if len(png) == 0 {
		return 0
	}
	h, _, _ := procCreateIconFromResEx.Call(uintptr(unsafe.Pointer(&png[0])), uintptr(len(png)), 1, 0x00030000, uintptr(size), uintptr(size), 0)
	return h
}

func messageBox(title, text string) {
	t, _ := syscall.UTF16PtrFromString(title)
	m, _ := syscall.UTF16PtrFromString(text)
	procMessageBoxW.Call(0, uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(t)), 0x40) // MB_ICONINFORMATION
}

// runDesktop opens Liftside in its own window (Microsoft Edge WebView2, no browser
// bar) and returns when the window is closed. It returns false if WebView2 is missing.
func runDesktop(url string) bool {
	data := filepath.Join(os.Getenv("LOCALAPPDATA"), "Liftside", "WebView2")
	w := webview2.NewWithOptions(webview2.WebViewOptions{
		AutoFocus: true,
		DataPath:  data,
		WindowOptions: webview2.WindowOptions{
			Title:  "Liftside",
			Width:  1366,
			Height: 860,
			Center: true,
		},
	})
	if w == nil {
		messageBox("Liftside", "Liftside needs the Microsoft Edge WebView2 Runtime, which this PC does not have.\n\n"+
			"Install it from Microsoft (search \"WebView2 Runtime download\"), then start Liftside again.\n\n"+
			"For now Liftside will open in your web browser.")
		openBrowser(url)
		return false
	}
	defer w.Destroy()
	w.SetSize(1024, 680, webview2.HintMin)
	hwnd := uintptr(w.Window())
	if big := iconFrom(icon48, 48); big != 0 {
		procSendMessageW.Call(hwnd, wmSetIcon, iconBig, big)
	} else if big := iconFrom(icon32, 32); big != 0 {
		procSendMessageW.Call(hwnd, wmSetIcon, iconBig, big)
	}
	if small := iconFrom(icon16, 16); small != 0 {
		procSendMessageW.Call(hwnd, wmSetIcon, iconSmall, small)
	}
	w.Init("window.liftsideDesktop = true;")
	w.Navigate(url)
	w.Run()
	return true
}
