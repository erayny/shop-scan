package main

import (
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"time"
)

type dashRow struct {
	pid       byte
	lo, hi    float64 // display scale, metric
	warn, hi2 float64 // amber from warn, red from hi2 (metric); 0 = none
}

var dashRows = []dashRow{
	{pid: 0x0C, lo: 0, hi: 6000, warn: 4500, hi2: 5500},
	{pid: 0x05, lo: -40, hi: 130, warn: 105, hi2: 115},
	{pid: 0x04, lo: 0, hi: 100},
	{pid: 0x0B, lo: 0, hi: 250},
	{pid: 0x23, lo: 0, hi: 2000},
	{pid: 0x10, lo: 0, hi: 150},
	{pid: 0x0D, lo: 0, hi: 200},
	{pid: 0x11, lo: 0, hi: 100},
	{pid: 0x5C, lo: -40, hi: 150, warn: 130, hi2: 140},
}

// dashFrame renders one screen of the live console dashboard.
func dashFrame(s *Session, vin string, codes int, milOn bool, values map[byte]float64, pids []byte, volts float64, imperial bool, frame int) string {
	const w = 72
	var b strings.Builder
	head := []string{
		label("Vehicle  ") + strong(vin) + "   " + label("Modules ") + strings.Join(s.Ecus, " "),
		label("Link     ") + s.Device,
		label("         ") + s.Setup.Name,
	}
	mil := okMark() + " " + paint(cGreen, "Check engine light off")
	if milOn {
		mil = badMark() + " " + paint(cBold+cRed, "CHECK ENGINE LIGHT ON")
	}
	cs := okMark() + " " + paint(cGreen, "no stored codes")
	if codes > 0 {
		cs = warnMark() + " " + paint(cAmber, fmt.Sprintf("%d stored code(s): run `test`", codes))
	}
	head = append(head, mil+"     "+cs)
	if volts > 0 {
		vc, note := cGreen, "charging"
		switch {
		case volts < 12.0:
			vc, note = cRed, "low"
		case volts < 13.2:
			vc, note = cAmber, "engine off / not charging"
		}
		head = append(head, label("Battery  ")+paint(cBold+vc, fmt.Sprintf("%.1f V", volts))+" "+label(note))
	}
	b.WriteString(box("LIFTSIDE · LIVE", head, w))
	var lines []string
	for _, r := range dashRows {
		if !containsPid(pids, r.pid) {
			continue
		}
		d := pidDefs[r.pid]
		v, ok := values[r.pid]
		name := padRight(d.name, 26)
		if !ok {
			lines = append(lines, name+paint(cDim+cGrey, strings.Repeat("·", 28))+"  "+label("no reading"))
			continue
		}
		col := cTeal
		switch {
		case r.hi2 != 0 && v >= r.hi2:
			col = cRed
		case r.warn != 0 && v >= r.warn:
			col = cAmber
		}
		shown, unit := convert(d, v, imperial)
		digits := 0
		if unit == "%" || unit == "V" || unit == "psi" || unit == "g/s" || unit == "λ" {
			digits = 1
		}
		lines = append(lines, name+bar(v, r.lo, r.hi, 28, col)+"  "+paint(cBold+col, fmt.Sprintf("%8.*f", digits, shown))+" "+label(unit))
	}
	spin := []string{"|", "/", "-", "\\"}[frame%4]
	b.WriteString(box("SENSORS "+paint(cTeal, spin), lines, w))
	b.WriteString(label("  Ctrl+C to stop.  Values refresh continuously; amber and red mark warning and danger zones.") + "\n")
	return b.String()
}

func containsPid(ps []byte, p byte) bool {
	for _, x := range ps {
		if x == p {
			return true
		}
	}
	return false
}

// runDash shows a full-screen live dashboard in the console until Ctrl+C (or maxFrames > 0 for tests).
func runDash(w io.Writer, s *Session, imperial bool, maxFrames int) int {
	vin := "not reported"
	if r, _ := s.Request([]byte{0x09, 0x02}, 2*time.Second); len(r) > 0 {
		if e := engineReply(r); len(e.Data) > 3 {
			vin = strings.TrimSpace(strings.Trim(string(e.Data[3:]), "\x00"))
		}
	}
	codes, milOn := 0, false
	if r, _ := s.Request([]byte{0x01, 0x01}, time.Second); len(r) > 0 {
		for _, rp := range r {
			if len(rp.Data) >= 3 {
				codes += int(rp.Data[2] & 0x7F)
				milOn = milOn || rp.Data[2]&0x80 != 0
			}
		}
	}
	sup := supportedPids(s)
	var pids []byte
	for _, r := range dashRows {
		if sup[r.pid] || len(sup) == 0 {
			pids = append(pids, r.pid)
		}
	}
	engine := s.Ecus[0]
	for _, e := range s.Ecus {
		if e == "7E8" || e == "10" {
			engine = e
		}
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt)
	defer signal.Stop(stop)
	if useColor {
		fmt.Fprint(w, "\x1b[?25l\x1b[2J") // hide cursor, clear
		defer fmt.Fprint(w, "\x1b[?25h")
	}
	values := map[byte]float64{}
	misses := map[byte]int{}
	var volts float64
	for frame := 0; maxFrames == 0 || frame < maxFrames; frame++ {
		select {
		case <-stop:
			fmt.Fprintln(w, "\n  Stopped.")
			return 0
		default:
		}
		for _, p := range pids {
			if misses[p] >= 3 {
				continue
			}
			r, err := s.RequestECU(engine, []byte{0x01, p}, 500*time.Millisecond)
			if rp := engineReply(r); err == nil && rp != nil && len(rp.Data) >= 2+pidDefs[p].bytes && rp.Data[1] == p {
				values[p] = pidDefs[p].f(rp.Data[2:])
				misses[p] = 0
			} else {
				misses[p]++
				delete(values, p)
			}
		}
		if frame%10 == 0 {
			if v, err := s.Volts(); err == nil {
				volts = v
			}
		}
		out := dashFrame(s, vin, codes, milOn, values, pids, volts, imperial, frame)
		if useColor {
			fmt.Fprint(w, "\x1b[H"+out+"\x1b[J")
		} else {
			fmt.Fprint(w, out)
		}
		time.Sleep(150 * time.Millisecond)
	}
	return 0
}
