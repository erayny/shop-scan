package main

import (
	"encoding/csv"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"time"
)

type pidDef struct {
	name, unit, kind string // kind: temp | speed | pressure | ""
	bytes            int
	f                func(b []byte) float64
}

// Same sensors and formulas as the web app (SAE J1979 mode 01).
var pidDefs = map[byte]pidDef{
	0x04: {"Engine load", "%", "", 1, func(b []byte) float64 { return float64(b[0]) * 100 / 255 }},
	0x05: {"Coolant temperature", "°C", "temp", 1, func(b []byte) float64 { return float64(b[0]) - 40 }},
	0x06: {"Short term fuel trim (bank 1)", "%", "", 1, func(b []byte) float64 { return (float64(b[0]) - 128) * 100 / 128 }},
	0x07: {"Long term fuel trim (bank 1)", "%", "", 1, func(b []byte) float64 { return (float64(b[0]) - 128) * 100 / 128 }},
	0x08: {"Short term fuel trim (bank 2)", "%", "", 1, func(b []byte) float64 { return (float64(b[0]) - 128) * 100 / 128 }},
	0x09: {"Long term fuel trim (bank 2)", "%", "", 1, func(b []byte) float64 { return (float64(b[0]) - 128) * 100 / 128 }},
	0x0B: {"Intake manifold pressure", "kPa", "pressure", 1, func(b []byte) float64 { return float64(b[0]) }},
	0x0C: {"Engine RPM", "rpm", "", 2, func(b []byte) float64 { return (256*float64(b[0]) + float64(b[1])) / 4 }},
	0x0D: {"Vehicle speed", "km/h", "speed", 1, func(b []byte) float64 { return float64(b[0]) }},
	0x0E: {"Ignition timing advance", "°", "", 1, func(b []byte) float64 { return float64(b[0])/2 - 64 }},
	0x0F: {"Intake air temperature", "°C", "temp", 1, func(b []byte) float64 { return float64(b[0]) - 40 }},
	0x10: {"Mass air flow", "g/s", "", 2, func(b []byte) float64 { return (256*float64(b[0]) + float64(b[1])) / 100 }},
	0x11: {"Throttle position", "%", "", 1, func(b []byte) float64 { return float64(b[0]) * 100 / 255 }},
	// Diesel: rail pressure, EGR and wideband lambda.
	0x23: {"Fuel rail pressure", "bar", "bar", 2, func(b []byte) float64 { return 10 * (256*float64(b[0]) + float64(b[1])) / 100 }},
	0x2C: {"Commanded EGR", "%", "", 1, func(b []byte) float64 { return float64(b[0]) * 100 / 255 }},
	0x2D: {"EGR error", "%", "", 1, func(b []byte) float64 { return (float64(b[0]) - 128) * 100 / 128 }},
	0x34: {"Lambda, oxygen sensor 1 (wideband)", "λ", "", 2, func(b []byte) float64 { return 2 * (256*float64(b[0]) + float64(b[1])) / 65536 }},
	0x2F: {"Fuel level", "%", "", 1, func(b []byte) float64 { return float64(b[0]) * 100 / 255 }},
	0x42: {"Control module voltage", "V", "", 2, func(b []byte) float64 { return (256*float64(b[0]) + float64(b[1])) / 1000 }},
	0x46: {"Ambient air temperature", "°C", "temp", 1, func(b []byte) float64 { return float64(b[0]) - 40 }},
	0x5C: {"Engine oil temperature", "°C", "temp", 1, func(b []byte) float64 { return float64(b[0]) - 40 }},
}

var defaultLogPids = []byte{0x0C, 0x0D, 0x05, 0x04, 0x11, 0x06, 0x07, 0x10, 0x0B, 0x0F, 0x0E, 0x42, 0x23, 0x2C, 0x2D, 0x34}

func convert(d pidDef, v float64, imperial bool) (float64, string) {
	if imperial {
		switch d.kind {
		case "temp":
			return v*9/5 + 32, "°F"
		case "speed":
			return v * 0.621371, "mph"
		case "pressure":
			return v * 0.145038, "psi"
		case "bar":
			return v * 14.5038, "psi"
		}
	}
	return v, d.unit
}

func engineReply(r []Reply) *Reply {
	for i := range r {
		if r[i].Ecu == "7E8" || r[i].Ecu == "10" {
			return &r[i]
		}
	}
	if len(r) > 0 {
		return &r[0]
	}
	return nil
}

func supportedPids(s *Session) map[byte]bool {
	out := map[byte]bool{}
	for _, base := range []byte{0x00, 0x20, 0x40} {
		r, err := s.Request([]byte{0x01, base}, time.Second)
		if err != nil || len(r) == 0 {
			break
		}
		more := false
		for _, rp := range r {
			if len(rp.Data) < 6 || rp.Data[0] != 0x41 {
				continue
			}
			for i := 0; i < 32; i++ {
				if rp.Data[2+i/8]&(0x80>>(i%8)) != 0 {
					out[base+byte(i)+1] = true
				}
			}
			if rp.Data[5]&0x01 != 0 {
				more = true
			}
		}
		if !more {
			break
		}
	}
	return out
}

// runLog records live data to CSV until the time is up or Ctrl+C.
func runLog(w io.Writer, s *Session, seconds int, outPath, pidList string, imperial bool, interval time.Duration) int {
	if interval <= 0 {
		interval = 100 * time.Millisecond
	}
	sup := supportedPids(s)
	var pids []byte
	if pidList != "" {
		for _, h := range strings.Split(pidList, ",") {
			v, err := strconv.ParseUint(strings.TrimSpace(h), 16, 8)
			if _, ok := pidDefs[byte(v)]; err != nil || !ok {
				fmt.Fprintf(w, "Unknown sensor %q. Known: 04 05 06 07 08 09 0B 0C 0D 0E 0F 10 11 23 2C 2D 2F 34 42 46 5C\n", h)
				return 2
			}
			pids = append(pids, byte(v))
		}
	} else {
		for _, p := range defaultLogPids {
			if sup[p] || len(sup) == 0 {
				pids = append(pids, p)
			}
		}
	}
	if len(pids) == 0 {
		fmt.Fprintln(w, "The car reports none of the logged sensors.")
		return 1
	}
	if outPath == "" {
		outPath = time.Now().Format("liftside-live-20060102-150405.csv")
	}
	f, err := os.Create(outPath)
	if err != nil {
		fmt.Fprintln(w, "Cannot create", outPath, ":", err)
		return 1
	}
	defer f.Close()
	f.WriteString("\xEF\xBB\xBF") // so Excel reads the ° sign correctly
	cw := csv.NewWriter(f)
	head := []string{"Time (s)", "Clock"}
	for _, p := range pids {
		d := pidDefs[p]
		_, unit := convert(d, 0, imperial)
		head = append(head, fmt.Sprintf("%s (%s)", d.name, unit))
	}
	cw.Write(head)

	engine := s.Ecus[0]
	for _, e := range s.Ecus {
		if e == "7E8" || e == "10" {
			engine = e
		}
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt)
	defer signal.Stop(stop)
	start := time.Now()
	end := start.Add(time.Duration(seconds) * time.Second)
	rows := 0
	misses := map[byte]int{}
	fmt.Fprintf(w, "Recording %d sensors to %s for %d s. Press Ctrl+C to stop early.\n", len(pids), outPath, seconds)
	for time.Now().Before(end) {
		select {
		case <-stop:
			end = time.Now()
			continue
		default:
		}
		rowStart := time.Now()
		row := []string{fmt.Sprintf("%.2f", time.Since(start).Seconds()), time.Now().Format("15:04:05.000")}
		got := false
		for _, p := range pids {
			cell := ""
			// A sensor that stops answering is dropped after 3 misses so it does not slow every row.
			if misses[p] < 3 {
				r, err := s.RequestECU(engine, []byte{0x01, p}, 500*time.Millisecond)
				if rp := engineReply(r); err == nil && rp != nil && len(rp.Data) >= 2+pidDefs[p].bytes && rp.Data[0] == 0x41 && rp.Data[1] == p {
					v, _ := convert(pidDefs[p], pidDefs[p].f(rp.Data[2:]), imperial)
					prec := 2
					if pidDefs[p].unit == "λ" {
						prec = 3
					}
					cell = strconv.FormatFloat(v, 'f', prec, 64)
					got = true
					misses[p] = 0
				} else if misses[p]++; misses[p] == 3 {
					fmt.Fprintf(w, "\n  %s stopped answering; leaving it blank.\n", pidDefs[p].name)
				}
			}
			row = append(row, cell)
		}
		if got {
			cw.Write(row)
			rows++
			if rows%5 == 0 {
				cw.Flush()
				fmt.Fprintf(w, "\r  %4.0f s · %d rows", time.Since(start).Seconds(), rows)
			}
		}
		if wait := interval - time.Since(rowStart); wait > 0 {
			time.Sleep(wait)
		}
	}
	cw.Flush()
	fmt.Fprintf(w, "\nSaved %d rows to %s (opens in Excel or Google Sheets).\n", rows, outPath)
	if rows == 0 {
		return 1
	}
	return 0
}
