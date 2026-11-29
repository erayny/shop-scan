package main

import (
	"fmt"
	"io"
	"math"
	"os"
	"os/signal"
	"strings"
	"time"
)

// Same rules as src/obd/leancheck.ts; both are tested on tests/fixtures/lean-*.json.

var (
	leanPidsPetrol = []byte{0x0C, 0x06, 0x07, 0x08, 0x09, 0x10, 0x0B}
	leanPidsDiesel = []byte{0x0C, 0x23, 0x2C, 0x2D, 0x34, 0x10, 0x0B}
	leanCodes      = map[string]string{
		"P0171": "Lean, bank 1", "P0174": "Lean, bank 2",
		"P2187": "Lean at idle, bank 1 (often an air leak)", "P2189": "Lean at idle, bank 2 (often an air leak)",
		"P2195": "Front oxygen sensor stuck lean, bank 1", "P2197": "Front oxygen sensor stuck lean, bank 2",
		"P0087": "Fuel rail pressure too low (fuel supply)", "P0191": "Fuel rail pressure sensor range",
		"P0101": "Airflow (MAF) sensor reading out of range", "P0299": "Turbo underboost",
		"P0401": "EGR flow too low", "P0402": "EGR flow too high",
	}
)

const leanMinSamples = 8

type Sample map[byte]float64 // metric, keyed by PID; 0x0C is rpm

type Finding struct{ ID, Kind, Title, Detail, Next string }

type phaseStats struct {
	n    int
	mean map[byte]float64
	cv   map[byte]float64
}

func phaseOf(rpm float64, ok bool) string {
	switch {
	case !ok:
		return "other"
	case rpm >= 450 && rpm <= 1100:
		return "idle"
	case rpm >= 1800 && rpm <= 3200:
		return "cruise"
	}
	return "other"
}

func statsOf(rows []Sample) phaseStats {
	sums := map[byte][]float64{}
	for _, r := range rows {
		for k, v := range r {
			sums[k] = append(sums[k], v)
		}
	}
	st := phaseStats{n: len(rows), mean: map[byte]float64{}, cv: map[byte]float64{}}
	for k, v := range sums {
		m := 0.0
		for _, x := range v {
			m += x
		}
		m /= float64(len(v))
		sd := 0.0
		for _, x := range v {
			sd += (x - m) * (x - m)
		}
		sd = math.Sqrt(sd / float64(len(v)))
		st.mean[k] = m
		if m != 0 {
			st.cv[k] = sd / math.Abs(m)
		}
	}
	return st
}

func pctS(v float64) string { return fmt.Sprintf("%+.1f%%", v) }

func analyzeLean(rows []Sample, diesel bool) (idle, cruise phaseStats, enough bool, f []Finding) {
	var ir, cr []Sample
	for _, r := range rows {
		rpm, ok := r[0x0C]
		switch phaseOf(rpm, ok) {
		case "idle":
			ir = append(ir, r)
		case "cruise":
			cr = append(cr, r)
		}
	}
	idle, cruise = statsOf(ir), statsOf(cr)
	enough = idle.n >= leanMinSamples && cruise.n >= leanMinSamples
	has := func(p byte) bool { _, a := idle.mean[p]; _, b := cruise.mean[p]; return a && b }
	add := func(id, kind, title, detail, next string) { f = append(f, Finding{id, kind, title, detail, next}) }

	if !enough {
		add("not-enough", "info", "Not enough readings yet",
			fmt.Sprintf("Need at least %d readings at idle (450–1100 rpm) and at 1800–3200 rpm. Got %d and %d.", leanMinSamples, idle.n, cruise.n),
			"Run the check again: idle first, then hold about 2,500 rpm.")
	} else if !diesel {
		if has(0x06) && has(0x07) {
			ti, tc := idle.mean[0x06]+idle.mean[0x07], cruise.mean[0x06]+cruise.mean[0x07]
			nums := fmt.Sprintf("Total fuel trim bank 1: %s at idle, %s at 2,500 rpm.", pctS(ti), pctS(tc))
			switch {
			case ti >= 10 && tc <= ti-6:
				add("lean-at-idle", "suggests", "Lean at idle, better at higher rpm",
					nums+" A lean condition that shrinks as airflow rises suggests unmetered air: an intake or vacuum leak, or a PCV / oil separator fault.",
					"Smoke-test the intake; check the PCV (oil cap test at idle); inspect hoses after the airflow sensor.")
			case ti >= 10 && tc >= ti+6:
				add("lean-under-load", "suggests", "Lean gets worse with load",
					nums+" This suggests fuel supply that can't keep up (pump, filter, pressure regulator) or, on a turbo engine, a boost leak.",
					"Test fuel pressure under load; boost-leak test on turbo engines.")
			case ti >= 10 && tc >= 10:
				add("lean-everywhere", "suggests", "Lean at idle and at 2,500 rpm",
					nums+" Lean by about the same amount at all speeds suggests the airflow (MAF) sensor reading low or low fuel pressure.",
					"Check airflow (g/s) against spec, clean or test the MAF, test fuel pressure.")
			case math.Abs(ti) < 10 && math.Abs(tc) < 10:
				add("trims-normal", "normal", "Fuel trims normal right now",
					nums+" The engine is not running lean at the moment. The fault may be intermittent or only under other conditions (cold start, hard acceleration).",
					"Check the freeze frame for the conditions when the code was set; road-test while recording.")
			}
			if has(0x08) && has(0x09) {
				if bi := idle.mean[0x08] + idle.mean[0x09]; ti >= 10 && bi < 5 {
					add("one-bank", "suggests", "Only bank 1 is lean",
						fmt.Sprintf("Bank 2 total trim at idle is %s. A one-bank problem points to that side: intake gasket, injector or an exhaust leak before its oxygen sensor.", pctS(bi)),
						"Inspect bank 1 intake runners, injectors and exhaust manifold.")
				}
			}
		}
	} else {
		if has(0x23) {
			ri, rc := idle.mean[0x23], cruise.mean[0x23]
			if rc < ri*1.1 {
				add("rail-no-rise", "suggests", "Rail pressure does not rise with rpm",
					fmt.Sprintf("Fuel rail pressure: %.0f bar at idle, %.0f bar at 2,500 rpm. It should climb clearly. This suggests fuel supply: clogged filter, air in the fuel, weak lift pump or high-pressure pump.", ri, rc),
					"Change or inspect the fuel filter; check for air in the lines; test lift pump pressure.")
			}
			if cruise.cv[0x23] > 0.08 {
				add("rail-unstable", "suggests", "Rail pressure unsteady at 2,500 rpm",
					fmt.Sprintf("Rail pressure varies by about ±%.0f%% while rpm is steady. This suggests air in the fuel or a supply restriction.", cruise.cv[0x23]*100),
					"Check fuel filter and lines for air; test lift pump.")
			}
		}
		ei, okI := idle.mean[0x2D]
		ec, okC := cruise.mean[0x2D]
		if okI || okC {
			if e := math.Max(math.Abs(ei), math.Abs(ec)); e > 10 {
				add("egr-error", "suggests", "EGR not following its command",
					fmt.Sprintf("EGR error averages about %.0f%% (it should stay near 0). This suggests a sticking or dirty EGR valve.", e),
					"Inspect and clean the EGR valve; check its wiring and actuator.")
			}
		}
		if has(0x34) {
			li, lc := idle.mean[0x34], cruise.mean[0x34]
			if li >= 1.99 && lc >= 1.99 {
				add("lambda-limit", "info", "Lambda reads at the limit of this sensor channel",
					"The value is pinned at about 2.0, so it cannot be judged from generic OBD here.", "Read lambda with the MaxiSys live data.")
			} else if lc >= li {
				add("lambda-no-drop", "suggests", "Lambda does not drop under load",
					fmt.Sprintf("Lambda %.2f at idle, %.2f at 2,500 rpm. A diesel normally gets richer (lower lambda) with load. This suggests too little fuel being delivered, or the sensor reading lean (exhaust leak before it, or an aging sensor).", li, lc),
					"Check for exhaust leaks around the turbo and DPF; compare with a known-good sensor reading.")
			}
		}
		suggests := false
		for _, x := range f {
			suggests = suggests || x.Kind == "suggests"
		}
		if !suggests {
			add("diesel-normal", "normal", "No lean pattern in this recording",
				"Rail pressure, EGR and lambda (as far as reported) look normal at idle and 2,500 rpm. The fault may be intermittent or appear under heavy load.",
				"Check the freeze frame; record during a road test under load.")
		}
	}
	if enough && has(0x10) && cruise.mean[0x10] < idle.mean[0x10]*1.5 {
		add("maf-flat", "suggests", "Airflow barely rises with rpm",
			fmt.Sprintf("Airflow %.1f g/s at idle, %.1f g/s at 2,500 rpm. It should roughly triple. This suggests the MAF reading low or an intake restriction.", idle.mean[0x10], cruise.mean[0x10]),
			"Inspect the air filter and intake; clean or test the MAF.")
	}
	return
}

func decodeDTCs(data []byte) []string {
	var out []string
	for i := 2; i+1 < len(data); i += 2 {
		a, b := data[i], data[i+1]
		if a == 0 && b == 0 {
			continue
		}
		out = append(out, fmt.Sprintf("%c%d%X%02X", "PCBU"[a>>6], (a>>4)&3, a&0x0F, b))
	}
	return out
}

// runLeanCheck guides the tech through idle then 2,500 rpm, then prints what the data suggests.
func runLeanCheck(w io.Writer, s *Session, imperial bool, maxWait time.Duration) int {
	diesel := false
	if r, _ := s.Request([]byte{0x01, 0x01}, time.Second); len(r) > 0 {
		if e := engineReply(r); len(e.Data) >= 4 {
			diesel = e.Data[3]&0x08 != 0
		}
	}
	codes := map[string]bool{}
	for _, mode := range []byte{0x03, 0x07} {
		r, _ := s.Request([]byte{mode}, 2*time.Second)
		for _, rp := range r {
			for _, c := range decodeDTCs(rp.Data) {
				codes[c] = true
			}
		}
	}
	sup := supportedPids(s)
	want := leanPidsPetrol
	kind := "Petrol"
	if diesel {
		want, kind = leanPidsDiesel, "Diesel"
	}
	var pids []byte
	for _, p := range want {
		if sup[p] {
			pids = append(pids, p)
		}
	}
	if !sup[0x0C] {
		fmt.Fprintln(w, "This car does not report engine RPM over OBD-II, so the lean check cannot tell idle from 2,500 rpm.")
		return 1
	}
	names := []string{}
	for _, p := range pids {
		names = append(names, pidDefs[p].name)
	}
	fmt.Fprint(w, box("LEAN CHECK · "+strings.ToUpper(kind)+" ENGINE", []string{label("Recording ") + strings.Join(names, ", ")}, 76))
	for c := range codes {
		if h, ok := leanCodes[c]; ok {
			fmt.Fprintf(w, "%s Related code on this car: %s  %s\n", warnMark(), paint(cBold+cAmber, c), h)
		}
	}
	fmt.Fprintln(w, "\n"+label("Engine warm, park or neutral. Ctrl+C finishes early."))
	fmt.Fprintln(w, paint(cBold+cTeal, "STEP 1")+"  let it "+strong("IDLE")+".   "+paint(cBold+cTeal, "STEP 2")+"  when told, hold about "+strong("2,500 rpm")+".")

	engine := s.Ecus[0]
	for _, e := range s.Ecus {
		if e == "7E8" || e == "10" {
			engine = e
		}
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt)
	defer signal.Stop(stop)
	var rows []Sample
	ni, nc, told := 0, 0, false
	deadline := time.Now().Add(maxWait)
loop:
	for time.Now().Before(deadline) && (ni < 15 || nc < 15) {
		select {
		case <-stop:
			break loop
		default:
		}
		smp := Sample{}
		for _, p := range pids {
			r, err := s.RequestECU(engine, []byte{0x01, p}, 500*time.Millisecond)
			if rp := engineReply(r); err == nil && rp != nil && len(rp.Data) >= 2+pidDefs[p].bytes && rp.Data[1] == p {
				smp[p] = pidDefs[p].f(rp.Data[2:])
			}
		}
		rpm, ok := smp[0x0C]
		if !ok {
			continue
		}
		rows = append(rows, smp)
		switch phaseOf(rpm, true) {
		case "idle":
			ni++
		case "cruise":
			nc++
		}
		if ni >= 15 && !told {
			fmt.Fprintln(w, "\n"+paint(cBold+cBgTeal+cWhite, "  >> IDLE DONE: NOW HOLD ABOUT 2,500 RPM <<  "))
			told = true
		}
		fmt.Fprintf(w, "\r  %s %s   %s %s   %s %s   ", label("now"), paint(cBold+cWhite, fmt.Sprintf("%4.0f rpm", rpm)), label("idle"), progress(ni, 15, 15), label("2,500 rpm"), progress(nc, 15, 15))
		time.Sleep(100 * time.Millisecond)
	}
	idle, cruise, _, findings := analyzeLean(rows, diesel)
	fmt.Fprintln(w, "\n\n"+paint(cBold+cWhite, "WHAT THE DATA SUGGESTS")+label("  (a guide for where to test next, not a diagnosis)"))
	for _, f := range findings {
		tag := map[string]string{"suggests": "[!] " + warnMark(), "normal": "[ok] " + okMark(), "info": "[i] " + paint(cTeal, "●")}[f.Kind]
		col := map[string]string{"suggests": cAmber, "normal": cGreen, "info": cTeal}[f.Kind]
		fmt.Fprintf(w, "\n%s %s\n    %s\n", tag, paint(cBold+col, f.Title), f.Detail)
		if f.Next != "" {
			fmt.Fprintf(w, "    %s %s\n", paint(cBold+cTeal, "Next:"), f.Next)
		}
	}
	fmt.Fprintf(w, "\n%-38s %14s %14s\n", fmt.Sprintf("Sensor (%d / %d readings)", idle.n, cruise.n), "Idle", "2,500 rpm")
	for _, p := range pids {
		show := func(st phaseStats) string {
			v, ok := st.mean[p]
			if !ok {
				return "—"
			}
			c, unit := convert(pidDefs[p], v, imperial)
			return fmt.Sprintf("%.2f %s", c, unit)
		}
		fmt.Fprintf(w, "%-38s %14s %14s\n", pidDefs[p].name, show(idle), show(cruise))
	}
	for _, p := range want {
		if !sup[p] && p != 0x08 && p != 0x09 {
			fmt.Fprintf(w, "Not reported by this car: %s (use the MaxiSys live data)\n", pidDefs[p].name)
		}
	}
	return 0
}
