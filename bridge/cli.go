package main

import (
	"encoding/hex"
	"fmt"
	"io"
	"strings"
	"time"
)

// runCLI handles `liftside-bridge devices | test | send <hex>`. Same safety
// rules as the app: only OBD-II services 01 02 03 04 07 09 0A.
type logOpts struct {
	Frames   int // dash: stop after this many frames (tests); 0 = until Ctrl+C
	Seconds  int
	Out      string
	Pids     string
	Imperial bool
	Interval time.Duration
}

func runCLI(w io.Writer, srv *Server, args []string, device string, lo logOpts) int {
	devs, err := srv.devices()
	if err != nil {
		fmt.Fprintln(w, "Could not read the J2534 driver list:", err)
		return 1
	}
	if args[0] == "devices" {
		if len(devs) == 0 {
			fmt.Fprintln(w, badMark()+" "+paint(cRed, "No J2534 devices are registered with Windows.")+" Install the device's J2534 driver.")
			return 1
		}
		for _, d := range devs {
			fit := okMark() + " " + paint(cGreen, "this program can load it")
			if d.Bits != 0 && d.Bits != processBitsAll() {
				fit = warnMark() + " " + paint(cAmber, fmt.Sprintf("needs the %d-bit program", d.Bits))
			}
			fmt.Fprint(w, box(d.Name, []string{
				label("vendor    ") + d.Vendor,
				label("driver    ") + d.Library + fmt.Sprintf(" (%d-bit)", d.Bits),
				label("protocols ") + d.Protocols,
				fit,
			}, 72))
		}
		return 0
	}
	if args[0] != "test" && args[0] != "send" && args[0] != "log" && args[0] != "leancheck" && args[0] != "dash" {
		fmt.Fprintln(w, "Commands: devices | test | dash | send <hex> | log | leancheck   (options: -device \"name\")")
		return 2
	}
	var dev *Device
	for i := range devs {
		if device == "" || strings.EqualFold(devs[i].Name, device) {
			dev = &devs[i]
			break
		}
	}
	if dev == nil {
		fmt.Fprintln(w, "Device not found. Run `devices` to see the names.")
		return 1
	}
	var payload []byte
	if args[0] == "send" {
		if len(args) < 2 || !hexRe.MatchString(args[1]) {
			fmt.Fprintln(w, "Usage: send <hex>, for example: send 0902")
			return 2
		}
		payload, _ = hex.DecodeString(args[1])
		if !allowedService[payload[0]] {
			fmt.Fprintf(w, "Service %02X is not allowed: only OBD-II reads (01 02 03 07 09 0A) and clear codes (04).\n", payload[0])
			return 2
		}
	}
	fmt.Fprintf(w, "%s %s\n%s %s\n", label("Device"), strong(dev.Name), label("Driver"), dev.Library)
	pt, err := srv.opener(*dev)
	if err != nil {
		fmt.Fprintln(w, badMark()+" "+paint(cRed, "FAILED to load driver: ")+err.Error())
		return 1
	}
	fmt.Fprintln(w, okMark()+" Driver loaded. "+label("Opening device and looking for the car..."))
	sess, err := OpenSession(pt, dev.Name)
	if err != nil {
		fmt.Fprintln(w, badMark()+" "+paint(cRed, "FAILED: ")+err.Error())
		return 1
	}
	defer sess.Close()
	fmt.Fprintf(w, "%s Car found on %s. Modules: %s\n", okMark(), strong(sess.Setup.Name), strings.Join(sess.Ecus, ", "))
	show := func(label string, p []byte) {
		r, err := sess.Request(p, 3*time.Second)
		if err != nil {
			fmt.Fprintf(w, "%-10s ERROR %v\n", label, err)
			return
		}
		if len(r) == 0 {
			fmt.Fprintf(w, "%-10s no answer\n", label)
		}
		for _, x := range r {
			fmt.Fprintf(w, "%-10s %s: % X\n", label, x.Ecu, x.Data)
		}
	}
	if args[0] == "send" {
		show(strings.ToUpper(args[1]), payload)
		return 0
	}
	if args[0] == "log" {
		return runLog(w, sess, lo.Seconds, lo.Out, lo.Pids, lo.Imperial, lo.Interval)
	}
	if args[0] == "dash" {
		return runDash(w, sess, lo.Imperial, lo.Frames)
	}
	if args[0] == "leancheck" {
		return runLeanCheck(w, sess, lo.Imperial, 4*time.Minute)
	}
	if v, err := sess.Volts(); err == nil {
		fmt.Fprintf(w, "Battery    %.1f V\n", v)
	} else {
		fmt.Fprintln(w, "Battery    not reported:", err)
	}
	show("VIN 0902", []byte{0x09, 0x02})
	show("MIL 0101", []byte{0x01, 0x01})
	show("Codes 03", []byte{0x03})
	show("Pending 07", []byte{0x07})
	show("Perm 0A", []byte{0x0A})
	fmt.Fprintln(w, "Test finished. Copy everything above and send it to whoever is helping you.")
	return 0
}
