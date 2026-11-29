package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

func open(t *testing.T, car string) *Session {
	t.Helper()
	pt, err := newSimPassThru(car)
	if err != nil {
		t.Fatal(err)
	}
	s, err := OpenSession(pt, "Demo")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestDetects11BitCAN(t *testing.T) {
	s := open(t, "benz")
	if s.Setup.Family != "can11" || s.Setup.Baud != 500000 {
		t.Fatalf("setup %+v", s.Setup)
	}
	if strings.Join(s.Ecus, ",") != "7E8,7E9" {
		t.Fatalf("ecus %v", s.Ecus)
	}
}

func TestDetects29BitCAN(t *testing.T) {
	s := open(t, "lexus29")
	if s.Setup.Family != "can29" {
		t.Fatalf("setup %+v", s.Setup)
	}
	if strings.Join(s.Ecus, ",") != "10,18" {
		t.Fatalf("ecus %v", s.Ecus)
	}
}

func TestLoopbackAndFirstFrameIgnored_VINRead(t *testing.T) {
	s := open(t, "benz")
	r, err := s.Request([]byte{0x09, 0x02}, time.Second)
	if err != nil || len(r) != 1 || r[0].Ecu != "7E8" {
		t.Fatalf("replies %+v err %v", r, err)
	}
	if got := string(r[0].Data[3:]); got != "WDDNG8GB0AA000215" {
		t.Fatalf("vin %q", got)
	}
}

func TestCodesAndClear(t *testing.T) {
	s := open(t, "benz")
	r, _ := s.Request([]byte{0x03}, time.Second)
	if len(r) != 2 || r[0].Data[1] != 2 {
		t.Fatalf("03 replies %+v", r)
	}
	s.Request([]byte{0x04}, time.Second)
	r, _ = s.Request([]byte{0x03}, time.Second)
	if r[0].Data[1] != 0 {
		t.Fatalf("codes not cleared %+v", r)
	}
	r, _ = s.Request([]byte{0x0A}, time.Second)
	if r[0].Data[1] != 1 {
		t.Fatalf("permanent code should stay %+v", r)
	}
}

func TestVoltage(t *testing.T) {
	v, err := open(t, "benz").Volts()
	if err != nil || v != 12.4 {
		t.Fatalf("volts %v %v", v, err)
	}
}

func do(t *testing.T, h http.Handler, method, path, body string, hdr map[string]string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Host = "127.0.0.1:8534"
	if method == "POST" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range hdr {
		if k == "Host" {
			req.Host = v
		} else {
			req.Header.Set(k, v)
		}
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	var out map[string]any
	json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func TestServerFlow(t *testing.T) {
	h := NewServer(8534, "benz").Handler()
	code, out := do(t, h, "GET", "/api/devices", "", nil)
	devs := out["devices"].([]any)
	if code != 200 || len(devs) != 1 {
		t.Fatalf("devices %d %v", code, out)
	}
	name := devs[0].(map[string]any)["name"].(string)
	code, out = do(t, h, "POST", "/api/connect", `{"device":"`+name+`"}`, nil)
	if code != 200 || out["family"] != "can11" {
		t.Fatalf("connect %d %v", code, out)
	}
	code, out = do(t, h, "POST", "/api/request", `{"hex":"0101","timeoutMs":1000}`, nil)
	reps := out["replies"].([]any)
	if code != 200 || len(reps) != 2 || reps[0].(map[string]any)["data"] != "410182"+"07E504" {
		t.Fatalf("request %d %v", code, out)
	}
	code, out = do(t, h, "GET", "/api/voltage", "", nil)
	if out["volts"].(float64) != 12.4 {
		t.Fatalf("voltage %v", out)
	}
}

func TestServerRefusesWritesAndStrangers(t *testing.T) {
	h := NewServer(8534, "benz").Handler()
	do(t, h, "POST", "/api/connect", `{"device":"Demo pass-thru (simulated benz)"}`, nil)
	cases := []struct {
		name, method, path, body string
		hdr                      map[string]string
		want                     int
	}{
		{"UDS write data by identifier", "POST", "/api/request", `{"hex":"2EF190"}`, nil, 403},
		{"UDS programming session", "POST", "/api/request", `{"hex":"1002"}`, nil, 403},
		{"not hex", "POST", "/api/request", `{"hex":"zz"}`, nil, 400},
		{"too long", "POST", "/api/request", `{"hex":"0102030405060708"}`, nil, 400},
		{"DNS rebinding host", "GET", "/api/devices", "", map[string]string{"Host": "evil.example:8534"}, 403},
		{"other website", "POST", "/api/request", `{"hex":"03"}`, map[string]string{"Origin": "https://evil.example"}, 403},
		{"form post", "POST", "/api/request", `hex=03`, map[string]string{"Content-Type": "application/x-www-form-urlencoded"}, 415},
		{"unknown device", "POST", "/api/connect", `{"device":"nope"}`, nil, 404},
	}
	for _, c := range cases {
		code, out := do(t, h, c.method, c.path, c.body, c.hdr)
		if code != c.want {
			t.Errorf("%s: got %d %v, want %d", c.name, code, out, c.want)
		}
	}
}

func TestNoCarAnswer(t *testing.T) {
	pt, _ := newSimPassThru("benz")
	pt.car.ecus = nil
	if _, err := OpenSession(pt, "Demo"); err == nil || !strings.Contains(err.Error(), "ignition") {
		t.Fatalf("want ignition hint, got %v", err)
	}
}

func TestCLI(t *testing.T) {
	var b strings.Builder
	if code := runCLI(&b, NewServer(8534, "benz"), []string{"test"}, "", logOpts{}); code != 0 {
		t.Fatalf("test exit %d\n%s", code, b.String())
	}
	out := b.String()
	for _, want := range []string{"Modules: 7E8, 7E9", "Battery    12.4 V", "57 44 44 4E 47", "43 02 04 42 04 46"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	b.Reset()
	if code := runCLI(&b, NewServer(8534, "benz"), []string{"send", "2EF190"}, "", logOpts{}); code != 2 || !strings.Contains(b.String(), "not allowed") {
		t.Fatalf("write should be refused: %d %s", code, b.String())
	}
}

func TestLogToCSV(t *testing.T) {
	path := t.TempDir() + "/live.csv"
	var b strings.Builder
	if code := runCLI(&b, NewServer(8534, "benz"), []string{"log"}, "", logOpts{Seconds: 1, Out: path, Imperial: true}); code != 0 {
		t.Fatalf("log exit %d\n%s", code, b.String())
	}
	data, _ := os.ReadFile(path)
	lines := strings.Split(strings.TrimSpace(strings.TrimPrefix(string(data), "\uFEFF")), "\n")
	if !strings.HasPrefix(lines[0], "Time (s),Clock,Engine RPM (rpm),Vehicle speed (mph),Coolant temperature (°F)") {
		t.Fatalf("header %q", lines[0])
	}
	if len(lines) < 2 || !strings.Contains(lines[1], ",750.00,") || !strings.Contains(lines[1], ",181.40") {
		t.Fatalf("rows %q", lines)
	}
}

func TestLogDropsSilentSensor(t *testing.T) {
	path := t.TempDir() + "/live.csv"
	var b strings.Builder
	start := time.Now()
	// 42 (module voltage) is not answered by the simulated car.
	runCLI(&b, NewServer(8534, "benz"), []string{"log"}, "", logOpts{Seconds: 3, Out: path, Pids: "0C,42", Imperial: true})
	data, _ := os.ReadFile(path)
	rows := len(strings.Split(strings.TrimSpace(string(data)), "\n")) - 1
	if !strings.Contains(b.String(), "Control module voltage stopped answering") {
		t.Fatalf("silent sensor not reported:\n%s", b.String())
	}
	if rows < 15 || rows > 35 {
		t.Fatalf("%d rows in %v: want about 10 per second", rows, time.Since(start))
	}
}

func TestPhysicalRequest(t *testing.T) {
	for _, car := range []string{"benz", "lexus29"} {
		s := open(t, car)
		r, err := s.RequestECU(s.Ecus[0], []byte{0x09, 0x02}, time.Second)
		if err != nil || len(r) != 1 || r[0].Ecu != s.Ecus[0] {
			t.Fatalf("%s: %+v %v", car, r, err)
		}
	}
}

func TestDieselPids(t *testing.T) {
	rail := pidDefs[0x23].f([]byte{0x0D, 0xAC})
	if rail != 350 {
		t.Fatalf("rail %v bar", rail)
	}
	if psi, unit := convert(pidDefs[0x23], rail, true); unit != "psi" || int(psi+0.5) != 5076 {
		t.Fatalf("rail %v %s", psi, unit)
	}
	if v := pidDefs[0x2D].f([]byte{0x70}); v != -12.5 {
		t.Fatalf("egr error %v", v)
	}
	if v := pidDefs[0x34].f([]byte{0xC0, 0x00, 0x80, 0x00}); v != 1.5 {
		t.Fatalf("lambda %v", v)
	}
}

func TestLeanFixtures(t *testing.T) {
	files, _ := filepath.Glob("../tests/fixtures/lean-*.json")
	if len(files) == 0 {
		t.Fatal("no fixtures")
	}
	for _, f := range files {
		raw, _ := os.ReadFile(f)
		var fx struct {
			Diesel bool
			Rows   []map[string]float64
			Expect []string
		}
		if err := json.Unmarshal(raw, &fx); err != nil {
			t.Fatal(err)
		}
		var rows []Sample
		for _, r := range fx.Rows {
			smp := Sample{}
			for k, v := range r {
				if k == "rpm" {
					smp[0x0C] = v
					continue
				}
				n, _ := strconv.ParseUint(k, 16, 8)
				smp[byte(n)] = v
			}
			rows = append(rows, smp)
		}
		_, _, enough, findings := analyzeLean(rows, fx.Diesel)
		var got []string
		for _, x := range findings {
			if x.Kind != "info" {
				got = append(got, x.ID)
			}
		}
		sort.Strings(got)
		sort.Strings(fx.Expect)
		if !enough || strings.Join(got, ",") != strings.Join(fx.Expect, ",") {
			t.Errorf("%s: got %v want %v", filepath.Base(f), got, fx.Expect)
		}
	}
}

func TestLeanCheckCommand(t *testing.T) {
	if testing.Short() {
		t.Skip("takes ~20 s")
	}
	var b strings.Builder
	code := runCLI(&b, NewServer(8534, "lean"), []string{"leancheck"}, "", logOpts{Imperial: true})
	out := stripANSI(b.String())
	if code != 0 || !strings.Contains(out, "Related code on this car: P0171") || !strings.Contains(out, "[!] ▲ Lean at idle, better at higher rpm") {
		t.Fatalf("exit %d\n%s", code, out)
	}
}

func TestServerDirectRequest(t *testing.T) {
	h := NewServer(8534, "benz").Handler()
	do(t, h, "POST", "/api/connect", `{"device":"Demo pass-thru (simulated benz)"}`, nil)
	code, out := do(t, h, "POST", "/api/request", `{"hex":"010C","ecu":"7E8"}`, nil)
	reps, _ := out["replies"].([]any)
	if code != 200 || len(reps) != 1 || reps[0].(map[string]any)["ecu"] != "7E8" {
		t.Fatalf("direct request %d %v", code, out)
	}
	if code, _ := do(t, h, "POST", "/api/request", `{"hex":"010C","ecu":"7E0"}`, nil); code != 400 {
		t.Fatalf("unknown module should be refused, got %d", code)
	}
}

func TestDashFrame(t *testing.T) {
	var b strings.Builder
	if code := runCLI(&b, NewServer(8534, "benz"), []string{"dash"}, "", logOpts{Imperial: true, Frames: 2}); code != 0 {
		t.Fatalf("dash exit %d", code)
	}
	out := stripANSI(b.String())
	for _, want := range []string{"LIFTSIDE · LIVE", "WDDNG8GB0AA000215", "CHECK ENGINE LIGHT ON", "Engine RPM", "750 rpm", "Battery  12.4 V"} {
		if !strings.Contains(out, want) {
			t.Errorf("dash missing %q:\n%s", want, out)
		}
	}
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, "│") && visibleLen(l) != 72 {
			t.Errorf("box line is %d wide, want 72: %q", visibleLen(l), l)
		}
	}
}
