package kuma

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/pcmehrdad/argo-mcp/internal/proxy"
)

// readOnlyEvents are Socket.IO events that do not mutate state and are allowed
// even when allowWrite is false.
var readOnlyEvents = map[string]bool{
	"getMonitor":          true,
	"getMonitorList":      true,
	"getMonitorBeats":     true,
	"getMaintenance":      true,
	"getMaintenanceList":  true,
	"getNotificationList": true,
	"getTagList":          true,
	"getStatusPage":       true,
	"getStatusPageList":   true,
	"getAPIKeyList":       true,
	"getSettings":         true,
	"getDockerHostList":   true,
	"getProxyList":        true,
	"info":                true,
}

// pushedReplies maps request events whose payload Kuma pushes as a separate server event;
// their ack only carries {ok: true}.
var pushedReplies = map[string]string{
	"getMonitorList":     "monitorList",
	"getMaintenanceList": "maintenanceList",
}

func isReadOnlyEvent(event string) bool {
	return readOnlyEvents[event]
}

func (c Credentials) hasSocketAuth() bool {
	return c.Token != "" || (c.Username != "" && c.Password != "")
}

func wsURL(baseURL string) (string, error) {
	u, err := url.Parse(baseURL)
	if err != nil {
		return "", err
	}
	switch u.Scheme {
	case "https":
		u.Scheme = "wss"
	case "http":
		u.Scheme = "ws"
	default:
		return "", fmt.Errorf("unsupported scheme %q", u.Scheme)
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/socket.io/"
	q := u.Query()
	q.Set("EIO", "4")
	q.Set("transport", "websocket")
	u.RawQuery = q.Encode()
	return u.String(), nil
}

type ackMsg struct {
	id   int
	body string
}

// session is one authenticated Engine.IO v4 / Socket.IO v4 WebSocket connection to Kuma.
// Server-pushed events are kept (latest payload per event name, latest heartbeat per monitor).
type session struct {
	conn    *websocket.Conn
	ctx     context.Context
	writeMu sync.Mutex
	acks    chan ackMsg
	done    chan struct{}
	readErr error
	nextAck int

	mu     sync.Mutex
	pushed map[string][]json.RawMessage
	beats  map[string]map[string]any
	notify chan struct{}
}

func dial(ctx context.Context, c Credentials) (*session, error) {
	if !c.hasSocketAuth() {
		return nil, fmt.Errorf("Socket.IO requires username+password or token (JWT) in instance YAML; an apiKey alone only covers /metrics and /api")
	}
	target, err := wsURL(c.BaseURL)
	if err != nil {
		return nil, err
	}
	dialer := websocket.Dialer{
		HandshakeTimeout: c.Timeout,
		TLSClientConfig:  &tls.Config{InsecureSkipVerify: c.TLSInsecure}, //nolint:gosec // controlled by instance tlsInsecure
		Proxy:            http.ProxyFromEnvironment,
	}
	if strings.TrimSpace(c.Proxy) != "" {
		pf, err := proxy.ProxyFunc(c.Proxy)
		if err != nil {
			return nil, err
		}
		dialer.Proxy = pf
		u, _ := proxy.Parse(c.Proxy)
		if u != nil && (u.Scheme == proxy.SchemeSOCKS5 || u.Scheme == proxy.SchemeSOCKS5H) {
			// gorilla maps both socks5 and socks5h through x/net FromURL, which
			// always sends the hostname. Honor local vs remote DNS ourselves.
			dial, derr := proxy.DialContext(c.Proxy, c.Timeout)
			if derr != nil {
				return nil, derr
			}
			dialer.Proxy = nil
			dialer.NetDialContext = dial
		}
	}
	conn, _, err := dialer.DialContext(ctx, target, http.Header{"Origin": {c.BaseURL}})
	if err != nil {
		return nil, proxy.RedactError(fmt.Errorf("kuma websocket dial: %w", err), c.Proxy)
	}
	s := &session{
		conn:   conn,
		ctx:    ctx,
		acks:   make(chan ackMsg, 16),
		done:   make(chan struct{}),
		pushed: map[string][]json.RawMessage{},
		beats:  map[string]map[string]any{},
		notify: make(chan struct{}, 1),
	}
	nsReady := make(chan struct{}, 1)
	go s.readLoop(nsReady)

	if err := s.write("40"); err != nil {
		s.close()
		return nil, fmt.Errorf("kuma namespace connect: %w", err)
	}
	select {
	case <-nsReady:
	case <-s.done:
		s.close()
		return nil, fmt.Errorf("kuma socket closed before namespace ready: %w", s.readErr)
	case <-ctx.Done():
		s.close()
		return nil, fmt.Errorf("kuma namespace connect timeout")
	}

	var loginRes any
	if c.Token != "" {
		loginRes, err = s.emit("loginByToken", []any{c.Token})
	} else {
		loginRes, err = s.emit("login", []any{map[string]string{
			"username": c.Username,
			"password": c.Password,
			"token":    "",
		}})
	}
	if err != nil {
		s.close()
		return nil, fmt.Errorf("kuma login: %w", err)
	}
	if m, ok := loginRes.(map[string]any); ok {
		if okVal, _ := m["ok"].(bool); !okVal {
			msg, _ := m["msg"].(string)
			if msg == "" {
				msg = "login failed"
			}
			s.close()
			return nil, fmt.Errorf("kuma login failed: %s", msg)
		}
	}
	return s, nil
}

func (s *session) close() { _ = s.conn.Close() }

func (s *session) write(msg string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.conn.WriteMessage(websocket.TextMessage, []byte(msg))
}

func (s *session) readLoop(nsReady chan<- struct{}) {
	defer close(s.done)
	for {
		_, raw, err := s.conn.ReadMessage()
		if err != nil {
			s.readErr = err
			return
		}
		msg := string(raw)
		switch {
		case msg == "2":
			_ = s.write("3")
		case strings.HasPrefix(msg, "40"):
			select {
			case nsReady <- struct{}{}:
			default:
			}
		case strings.HasPrefix(msg, "43"):
			id, body := splitAckID(msg[2:])
			s.acks <- ackMsg{id: id, body: body}
		case strings.HasPrefix(msg, "42"):
			_, body := splitAckID(msg[2:])
			s.storePush(body)
		}
	}
}

// splitAckID separates the numeric ack id Socket.IO puts in front of the JSON payload.
func splitAckID(s string) (int, string) {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	id, _ := strconv.Atoi(s[:i])
	return id, s[i:]
}

func (s *session) storePush(body string) {
	var arr []json.RawMessage
	if err := json.Unmarshal([]byte(body), &arr); err != nil || len(arr) == 0 {
		return
	}
	var name string
	if err := json.Unmarshal(arr[0], &name); err != nil || name == "" {
		return
	}
	args := arr[1:]

	s.mu.Lock()
	s.pushed[name] = args
	switch name {
	case "heartbeatList":
		if len(args) >= 2 {
			var list []map[string]any
			if json.Unmarshal(args[1], &list) == nil {
				if b := latestBeat(list); b != nil {
					s.setBeat(rawID(args[0]), b)
				}
			}
		}
	case "heartbeat":
		if len(args) >= 1 {
			var b map[string]any
			if json.Unmarshal(args[0], &b) == nil {
				s.setBeat(fmt.Sprint(b["monitorID"]), b)
			}
		}
	}
	s.mu.Unlock()

	select {
	case s.notify <- struct{}{}:
	default:
	}
}

// setBeat keeps the newest heartbeat per monitor; caller holds s.mu.
func (s *session) setBeat(id string, b map[string]any) {
	if id == "" || id == "<nil>" {
		return
	}
	if prev, ok := s.beats[id]; ok && toStr(prev["time"]) > toStr(b["time"]) {
		return
	}
	s.beats[id] = b
}

func rawID(raw json.RawMessage) string {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return ""
	}
	if f, ok := v.(float64); ok {
		return strconv.FormatInt(int64(f), 10)
	}
	return fmt.Sprint(v)
}

func latestBeat(list []map[string]any) map[string]any {
	var best map[string]any
	for _, b := range list {
		if best == nil || toStr(b["time"]) >= toStr(best["time"]) {
			best = b
		}
	}
	return best
}

// emit sends one event with an ack id and waits for the matching ack.
func (s *session) emit(event string, args []any) (any, error) {
	s.nextAck++
	id := s.nextAck
	frame, err := json.Marshal(append([]any{event}, args...))
	if err != nil {
		return nil, err
	}
	if err := s.write("42" + strconv.Itoa(id) + string(frame)); err != nil {
		return nil, fmt.Errorf("kuma emit %s: %w", event, err)
	}
	for {
		select {
		case a := <-s.acks:
			if a.id != id {
				continue
			}
			var arr []any
			if err := json.Unmarshal([]byte(a.body), &arr); err != nil {
				return a.body, nil
			}
			if len(arr) == 1 {
				return arr[0], nil
			}
			return arr, nil
		case <-s.done:
			return nil, fmt.Errorf("kuma socket closed waiting for %s: %w", event, s.readErr)
		case <-s.ctx.Done():
			return nil, fmt.Errorf("kuma timeout waiting for %s", event)
		}
	}
}

// pushedValue returns the first argument of the latest pushed event with that name.
func (s *session) pushedValue(name string) (any, bool) {
	s.mu.Lock()
	args, ok := s.pushed[name]
	s.mu.Unlock()
	if !ok || len(args) == 0 {
		return nil, false
	}
	var v any
	if json.Unmarshal(args[0], &v) != nil {
		return nil, false
	}
	return v, true
}

// waitUntil blocks until cond holds, the wait elapses, the socket closes or ctx ends.
func (s *session) waitUntil(cond func() bool, wait time.Duration) bool {
	timer := time.NewTimer(wait)
	defer timer.Stop()
	for {
		s.mu.Lock()
		ok := cond()
		s.mu.Unlock()
		if ok {
			return true
		}
		select {
		case <-s.notify:
		case <-timer.C:
			return false
		case <-s.done:
			return false
		case <-s.ctx.Done():
			return false
		}
	}
}

func (c Credentials) socketTimeout() time.Duration {
	if c.Timeout <= 0 {
		return 30 * time.Second
	}
	return c.Timeout
}

// socketCall logs in, emits one event and returns its ack. For events whose data Kuma pushes
// separately (getMonitorList → monitorList), the pushed payload is returned next to the ack.
func socketCall(ctx context.Context, c Credentials, event string, args []any) (any, error) {
	cctx, cancel := context.WithTimeout(ctx, c.socketTimeout())
	defer cancel()
	s, err := dial(cctx, c)
	if err != nil {
		return nil, err
	}
	defer s.close()

	res, err := s.emit(event, args)
	if err != nil {
		return nil, err
	}
	push, ok := pushedReplies[event]
	if !ok {
		return res, nil
	}
	s.waitUntil(func() bool { _, ok := s.pushed[push]; return ok }, 3*time.Second)
	out := map[string]any{"ack": res}
	if v, ok := s.pushedValue(push); ok {
		out[push] = v
	}
	return out, nil
}

// socketStatus builds the kuma_status monitor table from the monitorList and heartbeat events
// Kuma pushes after login. Unlike /metrics it also reports paused monitors.
func socketStatus(ctx context.Context, c Credentials) ([]map[string]any, string, error) {
	cctx, cancel := context.WithTimeout(ctx, c.socketTimeout())
	defer cancel()
	s, err := dial(cctx, c)
	if err != nil {
		return nil, "", err
	}
	defer s.close()

	hasList := func() bool { _, ok := s.pushed["monitorList"]; return ok }
	if !s.waitUntil(hasList, 5*time.Second) {
		if _, err := s.emit("getMonitorList", nil); err != nil {
			return nil, "", err
		}
		s.waitUntil(hasList, 5*time.Second)
	}
	raw, ok := s.pushedValue("monitorList")
	if !ok {
		return nil, "", fmt.Errorf("kuma did not send monitorList after login")
	}
	list := monitorEntries(raw)

	active := make([]string, 0, len(list))
	for _, m := range list {
		if isActive(m["active"]) {
			active = append(active, monitorID(m["id"]))
		}
	}
	s.waitUntil(func() bool {
		for _, id := range active {
			if _, ok := s.beats[id]; !ok {
				return false
			}
		}
		return true
	}, 10*time.Second)

	version := ""
	if info, ok := s.pushedValue("info"); ok {
		if m, ok := info.(map[string]any); ok {
			version = toStr(m["version"])
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]map[string]any, 0, len(list))
	for _, m := range list {
		id := monitorID(m["id"])
		rec := map[string]any{"id": id, "name": m["name"], "type": m["type"]}
		if u := toStr(m["url"]); u != "" {
			rec["url"] = u
		}
		if h := toStr(m["hostname"]); h != "" {
			rec["hostname"] = h
		}
		if p := m["port"]; p != nil && fmt.Sprint(p) != "" {
			rec["port"] = fmt.Sprint(p)
		}
		on := isActive(m["active"])
		rec["active"] = on
		b, hasBeat := s.beats[id]
		switch {
		case !on:
			rec["status"] = "paused"
		case hasBeat:
			code := int(toFloat(b["status"]))
			rec["status_code"] = code
			rec["status"] = statusName(float64(code))
		default:
			rec["status"] = "unknown"
		}
		if hasBeat {
			if t := toStr(b["time"]); t != "" {
				rec["last_check"] = t
			}
			if msg := toStr(b["msg"]); msg != "" {
				rec["msg"] = msg
			}
			if p, ok := b["ping"].(float64); ok {
				rec["response_time_ms"] = round(p)
			}
		}
		out = append(out, rec)
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, _ := strconv.Atoi(toStr(out[i]["id"]))
		b, _ := strconv.Atoi(toStr(out[j]["id"]))
		return a < b
	})
	return out, version, nil
}

// monitorEntries accepts Kuma's monitorList as an {id: monitor} object or a plain array.
func monitorEntries(raw any) []map[string]any {
	out := []map[string]any{}
	switch v := raw.(type) {
	case map[string]any:
		for k, item := range v {
			if m, ok := item.(map[string]any); ok {
				if m["id"] == nil {
					m["id"] = k
				}
				out = append(out, m)
			}
		}
	case []any:
		for _, item := range v {
			if m, ok := item.(map[string]any); ok {
				out = append(out, m)
			}
		}
	}
	return out
}

func monitorID(v any) string {
	if f, ok := v.(float64); ok {
		return strconv.FormatInt(int64(f), 10)
	}
	return fmt.Sprint(v)
}

func isActive(v any) bool {
	switch t := v.(type) {
	case bool:
		return t
	case float64:
		return t != 0
	case string:
		return t == "1" || strings.EqualFold(t, "true")
	default:
		return true
	}
}

func toFloat(v any) float64 {
	switch t := v.(type) {
	case float64:
		return t
	case bool:
		if t {
			return 1
		}
		return 0
	case string:
		f, _ := strconv.ParseFloat(t, 64)
		return f
	}
	return -1
}
