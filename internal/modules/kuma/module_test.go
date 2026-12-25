package kuma

import (
	"os"
	"path/filepath"
	"testing"
)

const sampleMetrics = `# HELP monitor_status Monitor Status (1 = UP, 0= DOWN, 2= PENDING, 3= MAINTENANCE)
# TYPE monitor_status gauge
monitor_status{monitor_id="4",monitor_name="Proxmox Services",monitor_type="ping",monitor_url="https://",monitor_hostname="195.201.194.199",monitor_port="443"} 1
monitor_status{monitor_id="5",monitor_name="example.app, Api",monitor_type="http",monitor_url="https://api.example.com/v1",monitor_hostname="null",monitor_port="null"} 0
monitor_status{monitor_id="6",monitor_name="blog",monitor_type="http",monitor_url="https://blog.example.com/",monitor_hostname="null",monitor_port="null"} 2
monitor_response_time{monitor_id="4",monitor_name="Proxmox Services",monitor_type="ping",monitor_url="https://",monitor_hostname="195.201.194.199",monitor_port="443"} 0.685
monitor_response_time_seconds{monitor_id="4",monitor_name="Proxmox Services",monitor_type="ping",monitor_url="https://",monitor_hostname="195.201.194.199",monitor_port="443",window="1d"} 0.0015088
monitor_uptime_ratio{monitor_id="4",monitor_name="Proxmox Services",monitor_type="ping",monitor_url="https://",monitor_hostname="195.201.194.199",monitor_port="443",window="1d"} 1
monitor_uptime_ratio{monitor_id="4",monitor_name="Proxmox Services",monitor_type="ping",monitor_url="https://",monitor_hostname="195.201.194.199",monitor_port="443",window="365d"} 0.99998193
monitor_cert_days_remaining{monitor_id="5",monitor_name="example.app, Api",monitor_type="http",monitor_url="https://api.example.com/v1",monitor_hostname="null",monitor_port="null"} 58
monitor_cert_is_valid{monitor_id="5",monitor_name="example.app, Api",monitor_type="http",monitor_url="https://api.example.com/v1",monitor_hostname="null",monitor_port="null"} 1
app_version{version="2.5.0",major="2",minor="5",patch="0"} 1
nodejs_gc_duration_seconds_bucket{le="0.01"} 3
broken line without value
`

func TestParseAndSummarize(t *testing.T) {
	samples := parseMetrics(sampleMetrics)
	later := ""
	for _, s := range samples {
		if s.Name == "app_version" {
			later = s.Labels["version"]
		}
	}
	if later != "2.5.0" {
		t.Fatalf("app_version not parsed: %q (%d samples)", later, len(samples))
	}
	monitors, version := summarize(samples)
	if version != "2.5.0" {
		t.Fatalf("version = %q", version)
	}
	if len(monitors) != 3 {
		t.Fatalf("want 3 monitors, got %d: %+v", len(monitors), monitors)
	}
	byID := map[string]map[string]any{}
	for _, m := range monitors {
		byID[m["id"].(string)] = m
	}
	m4 := byID["4"]
	if m4["status"] != "up" || m4["response_time_ms"] != 0.685 {
		t.Fatalf("monitor 4 wrong: %+v", m4)
	}
	if m4["hostname"] != "195.201.194.199" {
		t.Fatalf("hostname missing: %+v", m4)
	}
	up := m4["uptime_percent"].(map[string]float64)
	if up["1d"] != 100 || up["365d"] != 99.998 {
		t.Fatalf("uptime percent wrong: %+v", up)
	}
	perWindow, _ := m4["response_time_by_window"].(map[string]float64)
	if perWindow["1d_ms"] != 1.509 {
		t.Fatalf("window response time wrong: %+v", perWindow)
	}
	m5 := byID["5"]
	if m5["status"] != "down" || m5["name"] != "example.app, Api" {
		t.Fatalf("monitor 5 wrong (quoted label with comma): %+v", m5)
	}
	if m5["cert_days_remaining"] != 58.0 || m5["cert_valid"] != true {
		t.Fatalf("cert fields wrong: %+v", m5)
	}
	if byID["6"]["status"] != "pending" {
		t.Fatalf("monitor 6 wrong: %+v", byID["6"])
	}
}

func TestSummarizeFlagsStaleSeries(t *testing.T) {
	text := `monitor_status{monitor_id="54",monitor_name="cw",monitor_type="json-query",monitor_url="http://192.0.2.61:8003/health",monitor_hostname="null",monitor_port="null"} 0
monitor_status{monitor_id="54",monitor_name="cw",monitor_type="json-query",monitor_url="http://192.0.2.62:8003/health",monitor_hostname="null",monitor_port="null"} 1
monitor_status{monitor_id="55",monitor_name="ok",monitor_type="http",monitor_url="https://x",monitor_hostname="null",monitor_port="null"} 1
`
	monitors, _ := summarize(parseMetrics(text))
	if len(monitors) != 2 {
		t.Fatalf("want 2 monitors, got %+v", monitors)
	}
	stale, ok := monitors[0]["stale_series"].([]map[string]any)
	if !ok || len(stale) != 2 || stale[0]["status"] != "down" || stale[1]["status"] != "up" {
		t.Fatalf("stale series not flagged: %+v", monitors[0])
	}
	if _, ok := monitors[1]["stale_series"]; ok {
		t.Fatalf("single series must not be flagged: %+v", monitors[1])
	}
}

func TestParseSampleEscapes(t *testing.T) {
	s, ok := parseSample(`x{a="he said \"hi\", ok",b="2"} 3.5`)
	if !ok {
		t.Fatal("parse failed")
	}
	if s.Labels["a"] != `he said "hi", ok` || s.Labels["b"] != "2" || s.Value != 3.5 {
		t.Fatalf("bad parse: %+v", s)
	}
	if _, ok := parseSample("nope"); ok {
		t.Fatal("malformed line should be skipped")
	}
}

func TestLoadAll(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("ok.yaml", "id: k1\nbaseUrl: https://kuma.example.com/\napiKey: uk1_secret\n")
	write("pw.yaml", "id: k2\nbaseUrl: http://192.0.2.1:3001\nusername: mcp\npassword: uk2_secret\ntimeoutMs: 5000\n")
	write("bad.yaml", "id: k3\n")
	all, err := loadAll(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 {
		t.Fatalf("want 2, got %d: %+v", len(all), all)
	}
	if all[0].BaseURL != "https://kuma.example.com" || all[0].authLabel() != "apikey" {
		t.Fatalf("normalization wrong: %+v", all[0])
	}
	if all[1].authLabel() != "password" || all[1].Password != "uk2_secret" || all[1].Timeout.Seconds() != 5 {
		t.Fatalf("password config wrong: %+v", all[1])
	}
}

func TestWSURLAndReadOnlyGuard(t *testing.T) {
	u, err := wsURL("https://uptime.example.com")
	if err != nil || u != "wss://uptime.example.com/socket.io/?EIO=4&transport=websocket" {
		t.Fatalf("wsURL(https) = %q, %v", u, err)
	}
	u, err = wsURL("http://192.0.2.1:3001/")
	if err != nil || u != "ws://192.0.2.1:3001/socket.io/?EIO=4&transport=websocket" {
		t.Fatalf("wsURL(http) = %q, %v", u, err)
	}
	if !isReadOnlyEvent("getMonitor") {
		t.Fatal("getMonitor should be read-only")
	}
	if isReadOnlyEvent("pauseMonitor") || isReadOnlyEvent("deleteMonitor") {
		t.Fatal("mutating events must not be read-only")
	}
}

func TestHeaders(t *testing.T) {
	c := Credentials{APIKey: "uk1_x"}
	if h := c.headers()["Authorization"]; h == "" || h[:6] != "Basic " {
		t.Fatalf("api key must map to basic auth: %q", h)
	}
	c = Credentials{Username: "u", Password: "p"}
	if h := c.headers()["Authorization"]; h == "" {
		t.Fatal("basic auth missing")
	}
	if h := (Credentials{}).headers()["Authorization"]; h != "" {
		t.Fatalf("no auth expected: %q", h)
	}
}
