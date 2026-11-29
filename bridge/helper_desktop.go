//go:build windows && amd64 && desktop

package main

import (
	"bytes"
	_ "embed"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
)

// The 64-bit desktop program carries the 32-bit bridge so it can drive 32-bit
// J2534 drivers (a 64-bit process cannot load a 32-bit DLL).
//
//go:embed helper/liftside-bridge-32.exe
var helper32 []byte

const helperAvailable = true

// startHelper32 runs the 32-bit bridge hidden on 127.0.0.1:port and returns a
// function that stops it. It waits until the helper answers.
func startHelper32(port int) (func(), error) {
	dir := filepath.Join(appDir(), "x86")
	os.MkdirAll(dir, 0o755)
	path := filepath.Join(dir, "liftside-helper-32.exe")
	if cur, err := os.ReadFile(path); err != nil || !bytes.Equal(cur, helper32) {
		if err := os.WriteFile(path, helper32, 0o755); err != nil {
			return nil, fmt.Errorf("could not write the 32-bit helper: %w", err)
		}
		log.Printf("wrote %s (%d bytes)", path, len(helper32))
	}
	out, _ := os.OpenFile(filepath.Join(appDir(), "liftside-helper.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	cmd := exec.Command(path, "-no-browser", "-port", strconv.Itoa(port))
	cmd.Stdout, cmd.Stderr = out, out
	cmd.Env = append(os.Environ(), "NO_COLOR=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("could not start the 32-bit helper: %w", err)
	}
	log.Printf("started 32-bit helper, pid %d", cmd.Process.Pid)
	stop := func() {
		cmd.Process.Kill()
		cmd.Wait()
		if out != nil {
			out.Close()
		}
		log.Printf("stopped 32-bit helper")
	}
	url := fmt.Sprintf("http://127.0.0.1:%d/api/devices", port)
	for i := 0; i < 100; i++ {
		if r, err := http.Get(url); err == nil {
			r.Body.Close()
			if r.StatusCode == 200 {
				log.Printf("32-bit helper ready")
				return stop, nil
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	stop()
	return nil, fmt.Errorf("the 32-bit helper did not start; see liftside-helper.log")
}
