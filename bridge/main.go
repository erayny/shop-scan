// Liftside Bridge: lets the Liftside scan app use a J2534 pass-thru device
// (for example a MaxiFlash) on a Windows PC. It serves the app on
// http://127.0.0.1:8534 and talks to the device through its J2534 driver.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"time"
)

// defaultMode is "desktop" in Liftside-32.exe / Liftside-64.exe (set at build time):
// the app opens in its own window instead of a browser.
var defaultMode = "server"

// desktopDebug turns on the WebView2 inspector (right-click → Inspect). Set with -debug.
var desktopDebug bool

func main() {
	port := flag.Int("port", 8534, "port on 127.0.0.1")
	sim := flag.String("sim", "", "use a simulated device and car (benz, lexus29) instead of a real one")
	noBrowser := flag.Bool("no-browser", false, "do not open the browser")
	device := flag.String("device", "", "device name for test/send/log (default: the first one)")
	seconds := flag.Int("seconds", 60, "log: how long to record")
	out := flag.String("out", "", "log: CSV file to write (default liftside-live-<date>-<time>.csv)")
	pids := flag.String("pids", "", "log: sensors as hex PIDs, e.g. 0C,0D,05 (default: the common ones the car supports)")
	metric := flag.Bool("metric", false, "log: km/h, °C, kPa instead of mph, °F, psi")
	interval := flag.Duration("interval", 100*time.Millisecond, "log: shortest time between rows, e.g. 250ms or 1s")
	flag.BoolVar(&desktopDebug, "debug", false, "desktop program: allow right-click → Inspect for troubleshooting")
	flag.Usage = func() {
		fmt.Println("Liftside Bridge. Run with no command to start the app on http://127.0.0.1:8534/")
		fmt.Println("Commands:  devices          list J2534 drivers registered with Windows")
		fmt.Println("           test             connect to the car and print modules, VIN, voltage, codes")
		fmt.Println("           dash             full-screen live dashboard in this window (Ctrl+C to stop)")
		fmt.Println("           send <hex>       one OBD-II request, e.g. send 0902 (services 01 02 03 04 07 09 0A only)")
		fmt.Println("           log              record live data to a CSV file, e.g. -seconds 120 log")
		fmt.Println("           leancheck        guided idle / 2,500 rpm check for lean codes; says what the data suggests")
		flag.PrintDefaults()
	}
	flag.Parse()

	srv := NewServer(*port, *sim)
	desktopMode := defaultMode == "desktop"
	if !desktopMode {
		enableVT()
		fmt.Print(banner())
	}
	if flag.NArg() > 0 {
		os.Exit(runCLI(os.Stdout, srv, flag.Args(), *device, logOpts{Seconds: *seconds, Out: *out, Pids: *pids, Imperial: !*metric, Interval: *interval}))
	}
	url := fmt.Sprintf("http://127.0.0.1:%d/", *port)
	desktop := defaultMode == "desktop"
	if desktop && helperAvailable && onlyDrivers32(srv) {
		// 64-bit window, 32-bit driver: let the hidden 32-bit helper talk to the device.
		startLog()
		stop, err := startHelper32(*port)
		if err != nil {
			log.Printf("helper: %v", err)
			messageBox("Liftside", "Liftside could not start its 32-bit helper for your J2534 device:\n\n"+err.Error())
		} else {
			runDesktop(url)
			stop()
			return
		}
	}
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", *port))
	if err != nil {
		if desktop {
			// Liftside (or the bridge) is already running on this PC: just open a window onto it.
			runDesktop(url)
			return
		}
		fmt.Printf("Liftside Bridge cannot start: port %d is busy. Is it already running?\n", *port)
		pause()
		os.Exit(1)
	}
	if desktop {
		h := &http.Server{Handler: srv.Handler(), ReadHeaderTimeout: 5 * time.Second}
		go func() {
			if err := h.Serve(ln); err != nil && err != http.ErrServerClosed {
				log.Printf("server stopped: %v", err)
			}
		}()
		if !runDesktop(url) {
			// No WebView2: keep serving for the browser window we opened until the user quits.
			messageBox("Liftside", "Liftside is running in your browser. Click OK to stop it.")
		}
		srv.Close()
		h.Close()
		return
	}
	fmt.Println(okMark() + " " + strong("Liftside Bridge is running."))
	fmt.Println(label("  Open ") + paint(cBold+cTeal, url) + label(" in Chrome or Edge. Keep this window open while you scan; close it to stop."))
	fmt.Println(label("  Try ") + strong("liftside-bridge-32.exe dash") + label(" for a live dashboard right here in the console."))
	if devs, _ := srv.devices(); len(devs) == 0 {
		fmt.Println("  " + warnMark() + " " + paint(cAmber, "No J2534 device is installed on this PC yet.") + " Install your device's J2534 driver, then restart the bridge.")
	} else {
		for _, d := range devs {
			if d.Bits > 0 {
				fmt.Printf("  %s found %s %s\n", okMark(), strong(d.Name), label(fmt.Sprintf("(%d-bit driver)", d.Bits)))
			} else {
				fmt.Printf("  %s found %s\n", okMark(), strong(d.Name))
			}
		}
	}
	if !*noBrowser {
		openBrowser(url)
	}

	h := &http.Server{Handler: srv.Handler(), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		stop := make(chan os.Signal, 1)
		signal.Notify(stop, os.Interrupt)
		<-stop
		srv.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		h.Shutdown(ctx)
	}()
	if err := h.Serve(ln); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
}

// onlyDrivers32 is true when every registered J2534 driver is 32-bit and this program is 64-bit.
func onlyDrivers32(srv *Server) bool {
	if processBitsAll() != 64 {
		return false
	}
	devs, _ := srv.devices()
	n32 := 0
	for _, d := range devs {
		if d.Bits == 64 {
			return false
		}
		if d.Bits == 32 {
			n32++
		}
	}
	return n32 > 0
}

func openBrowser(url string) {
	if runtime.GOOS == "windows" {
		exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
	}
}

func pause() {
	if runtime.GOOS == "windows" {
		fmt.Print("Press Enter to close.")
		fmt.Scanln()
	}
}
