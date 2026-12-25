package kuma

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// fakeKuma mimics the Socket.IO frames Kuma sends: data is pushed as separate events after
// login / getMonitorList, and acks only carry {ok: true}.
func fakeKuma(t *testing.T) *httptest.Server {
	t.Helper()
	up := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	monitorList := `42["monitorList",{"1":{"id":1,"name":"api","type":"http","url":"https://api.example.com","active":true},` +
		`"2":{"id":2,"name":"db","type":"port","hostname":"192.0.2.5","port":5432,"active":1},` +
		`"3":{"id":3,"name":"old","type":"ping","hostname":"192.0.2.9","active":false}}]`
	mux := http.NewServeMux()
	mux.HandleFunc("/socket.io/", func(w http.ResponseWriter, r *http.Request) {
		conn, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		send := func(s string) { _ = conn.WriteMessage(websocket.TextMessage, []byte(s)) }
		send(`0{"sid":"x","pingInterval":25000,"pingTimeout":20000}`)
		for {
			_, raw, err := conn.ReadMessage()
			if err != nil {
				return
			}
			msg := string(raw)
			switch {
			case msg == "40":
				send(`40{"sid":"y"}`)
			case strings.HasPrefix(msg, `421["login"`):
				if !strings.Contains(msg, `"password":"pw"`) {
					send(`431[{"ok":false,"msg":"Incorrect username or password."}]`)
					continue
				}
				send(`431[{"ok":true,"token":"jwt"}]`)
				send(monitorList)
				send(`42["info",{"version":"2.0.0"}]`)
				send(`42["heartbeatList",1,[{"monitorID":1,"status":0,"time":"2026-12-25 09:00:00","msg":"old"},{"monitorID":1,"status":1,"time":"2026-12-25 10:00:00","msg":"200 - OK","ping":42}],true]`)
				send(`42["heartbeatList","2",[{"monitorID":2,"status":0,"time":"2026-12-25 10:00:00","msg":"timeout"}],true]`)
			case strings.HasPrefix(msg, `422["getMonitorList"`):
				send(monitorList)
				send(`432[{"ok":true}]`)
			}
		}
	})
	return httptest.NewServer(mux)
}

func TestSocketCallReturnsPushedMonitorList(t *testing.T) {
	srv := fakeKuma(t)
	defer srv.Close()
	c := Credentials{BaseURL: srv.URL, Username: "u", Password: "pw", Timeout: 5 * time.Second}
	res, err := socketCall(context.Background(), c, "getMonitorList", nil)
	if err != nil {
		t.Fatal(err)
	}
	m, ok := res.(map[string]any)
	if !ok {
		t.Fatalf("want map, got %T: %v", res, res)
	}
	list, ok := m["monitorList"].(map[string]any)
	if !ok || len(list) != 3 {
		t.Fatalf("monitorList missing: %+v", m)
	}
	if ack, _ := m["ack"].(map[string]any); ack["ok"] != true {
		t.Fatalf("ack missing: %+v", m)
	}
}

func TestSocketLoginFailure(t *testing.T) {
	srv := fakeKuma(t)
	defer srv.Close()
	c := Credentials{BaseURL: srv.URL, Username: "u", Password: "bad", Timeout: 5 * time.Second}
	if _, err := socketCall(context.Background(), c, "getMonitorList", nil); err == nil || !strings.Contains(err.Error(), "Incorrect") {
		t.Fatalf("want login error, got %v", err)
	}
}

func TestSocketStatus(t *testing.T) {
	srv := fakeKuma(t)
	defer srv.Close()
	c := Credentials{BaseURL: srv.URL, Username: "u", Password: "pw", Timeout: 5 * time.Second}
	monitors, version, err := socketStatus(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	if version != "2.0.0" || len(monitors) != 3 {
		t.Fatalf("version=%q monitors=%+v", version, monitors)
	}
	if monitors[0]["status"] != "up" || monitors[0]["response_time_ms"] != 42.0 || monitors[0]["msg"] != "200 - OK" {
		t.Fatalf("monitor 1 wrong (latest beat must win): %+v", monitors[0])
	}
	if monitors[1]["status"] != "down" || monitors[1]["port"] != "5432" {
		t.Fatalf("monitor 2 wrong: %+v", monitors[1])
	}
	if monitors[2]["status"] != "paused" || monitors[2]["active"] != false {
		t.Fatalf("monitor 3 wrong: %+v", monitors[2])
	}
}

func TestCollectStatusPrefersSocket(t *testing.T) {
	kuma := fakeKuma(t)
	defer kuma.Close()
	c := Credentials{BaseURL: kuma.URL, APIKey: "uk1_x", Username: "u", Password: "pw", Timeout: 5 * time.Second}
	monitors, _, source, err := collectStatus(context.Background(), c, "auto")
	if err != nil {
		t.Fatal(err)
	}
	if source != "socket" || len(monitors) != 3 {
		t.Fatalf("source=%s monitors=%d", source, len(monitors))
	}
}

func TestMetricsFallsBackToPassword(t *testing.T) {
	apiKeyAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte("u:uk1_x"))
	pwAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte("u:pw"))
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Header.Get("Authorization"))
		if r.Header.Get("Authorization") != pwAuth {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(sampleMetrics))
	}))
	defer srv.Close()
	c := Credentials{BaseURL: srv.URL, APIKey: "uk1_x", Username: "u", Password: "pw", Timeout: 5 * time.Second}
	// auto tries Socket.IO first; this server has no /socket.io/, so it must fall back to /metrics.
	monitors, _, source, err := collectStatus(context.Background(), c, "auto")
	if err != nil {
		t.Fatal(err)
	}
	if source != "metrics" || len(monitors) != 3 {
		t.Fatalf("source=%s monitors=%d", source, len(monitors))
	}
	var metricsAuth []string
	for _, a := range seen {
		if a == apiKeyAuth || a == pwAuth {
			metricsAuth = append(metricsAuth, a)
		}
	}
	if len(metricsAuth) != 2 || metricsAuth[0] != apiKeyAuth || metricsAuth[1] != pwAuth {
		t.Fatalf("auth order wrong: %v", seen)
	}
}

func TestSocketRequiresPasswordOrToken(t *testing.T) {
	c := Credentials{BaseURL: "http://127.0.0.1:1", APIKey: "uk1_x", Timeout: time.Second}
	if _, err := socketCall(context.Background(), c, "getMonitorList", nil); err == nil || !strings.Contains(err.Error(), "username+password") {
		t.Fatalf("want auth error, got %v", err)
	}
}
