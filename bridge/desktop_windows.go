//go:build windows

package main

import (
	"bytes"
	_ "embed"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime/debug"
	"syscall"
	"time"
	"unsafe"

	webview2 "github.com/jchv/go-webview2"
	"github.com/jchv/go-webview2/webviewloader"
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

func appDir() string {
	d := filepath.Join(os.Getenv("LOCALAPPDATA"), "Liftside")
	os.MkdirAll(d, 0o755)
	return d
}

// startLog sends log output to %LOCALAPPDATA%\Liftside\liftside.log (the desktop
// program has no console) and returns the log path.
var logStarted string

func startLog() string {
	if logStarted != "" {
		return logStarted
	}
	path := filepath.Join(appDir(), "liftside.log")
	logStarted = path
	if st, err := os.Stat(path); err == nil && st.Size() > 1<<20 {
		os.Remove(path)
	}
	if f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644); err == nil {
		log.SetOutput(f)
	}
	log.SetFlags(log.LstdFlags | log.Lmicroseconds)
	return path
}

// guard shows any crash in a message box and the log instead of vanishing silently.
func guard(logPath string) {
	if r := recover(); r != nil {
		log.Printf("CRASH: %v\n%s", r, debug.Stack())
		messageBox("Liftside stopped", fmt.Sprintf("Liftside hit an error and has to close:\n\n%v\n\nDetails are in:\n%s", r, logPath))
		os.Exit(1)
	}
}

// preloadWebView2Loader writes Microsoft's WebView2Loader.dll (bundled with the
// window library) to %LOCALAPPDATA%\Liftside\<arch> and loads it from disk.
// Otherwise the library loads it straight into memory, which fails on 32-bit
// Windows and closes the program before any window appears. Once a module named
// WebView2Loader.dll is loaded, the library's own lookup finds and uses it.
func preloadWebView2Loader() {
	arch := "x64"
	if processBits == 32 {
		arch = "x86"
	}
	dir := filepath.Join(appDir(), arch)
	path := filepath.Join(dir, "WebView2Loader.dll")
	if cur, err := os.ReadFile(path); err != nil || !bytes.Equal(cur, webviewloader.WebView2Loader) {
		os.MkdirAll(dir, 0o755)
		if err := os.WriteFile(path, webviewloader.WebView2Loader, 0o644); err != nil {
			log.Printf("could not write %s: %v", path, err)
			return
		}
		log.Printf("wrote %s (%d bytes)", path, len(webviewloader.WebView2Loader))
	}
	if _, err := syscall.LoadLibrary(path); err != nil {
		log.Printf("could not load %s: %v", path, err)
		return
	}
	log.Printf("loaded %s from disk", path)
}

// runDesktop opens Liftside in its own window (Microsoft Edge WebView2, no browser
// bar) and returns when the window is closed. It returns false if WebView2 is missing.
func runDesktop(url string) bool {
	logPath := startLog()
	defer guard(logPath)
	log.Printf("Liftside desktop starting (%d-bit), page %s, debug=%v", processBits, url, desktopDebug)
	preloadWebView2Loader()
	data := filepath.Join(appDir(), "WebView2")
	log.Printf("creating window")
	w := webview2.NewWithOptions(webview2.WebViewOptions{
		AutoFocus: true,
		Debug:     desktopDebug,
		DataPath:  data,
		WindowOptions: webview2.WindowOptions{
			Title:  "Liftside",
			Width:  1366,
			Height: 860,
			Center: true,
		},
	})
	if w == nil {
		log.Printf("WebView2 could not be created (runtime missing or failed to start)")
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
	log.Printf("window created")
	loaded := make(chan struct{}, 1)
	w.Bind("liftsideLoaded", func() {
		log.Printf("page loaded")
		select {
		case loaded <- struct{}{}:
		default:
		}
	})
	w.Bind("liftsideLog", func(msg string) { log.Printf("page: %s", msg) })
	w.Init(`window.liftsideDesktop = true;
window.addEventListener('error', (e) => { try { window.liftsideLog(String(e.message) + ' @ ' + e.filename + ':' + e.lineno); } catch (_) {} });
window.addEventListener('unhandledrejection', (e) => { try { window.liftsideLog('promise: ' + String(e.reason)); } catch (_) {} });
window.addEventListener('load', () => { try { window.liftsideLoaded(); } catch (_) {} });`)
	go func() {
		select {
		case <-loaded:
		case <-time.After(15 * time.Second):
			log.Printf("page did not finish loading within 15 s")
			w.Dispatch(func() {
				messageBox("Liftside", "The Liftside window has not finished loading after 15 seconds.\n\n"+
					"Please send a photo of this message and the file:\n"+logPath+"\n\n"+
					"Tip: you can also open "+url+" in Chrome or Edge while Liftside is running.")
			})
		}
	}()
	log.Printf("navigating to %s", url)
	w.Navigate(url)
	w.Run()
	log.Printf("window closed")
	return true
}
