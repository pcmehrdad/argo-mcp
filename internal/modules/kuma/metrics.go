package kuma

import (
	"sort"
	"strconv"
	"strings"
)

// sample is one Prometheus time series line: `name{a="b",c="d"} value`.
type sample struct {
	Name   string
	Labels map[string]string
	Value  float64
}

// parseMetrics parses the Prometheus text exposition format Kuma serves on /metrics.
// Comments, empty lines and malformed lines are ignored; # HELP / # TYPE are skipped.
func parseMetrics(text string) []sample {
	out := make([]sample, 0, 256)
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		s, ok := parseSample(line)
		if !ok {
			continue
		}
		out = append(out, s)
	}
	return out
}

func parseSample(line string) (sample, bool) {
	var s sample
	s.Labels = map[string]string{}

	open := strings.IndexByte(line, '{')
	if open < 0 {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			return s, false
		}
		s.Name = fields[0]
		v, err := strconv.ParseFloat(fields[1], 64)
		if err != nil {
			return sample{}, false
		}
		s.Value = v
		return s, true
	}

	s.Name = strings.TrimSpace(line[:open])
	rest := line[open+1:]
	end := -1
	inQuote := false
	for i := 0; i < len(rest); i++ {
		switch rest[i] {
		case '\\':
			i++
		case '"':
			inQuote = !inQuote
		case '}':
			if !inQuote {
				end = i
			}
		}
		if end >= 0 {
			break
		}
	}
	if end < 0 {
		return sample{}, false
	}
	if !parseLabels(rest[:end], s.Labels) {
		return sample{}, false
	}
	tail := strings.Fields(rest[end+1:])
	if len(tail) < 1 {
		return sample{}, false
	}
	v, err := strconv.ParseFloat(tail[0], 64)
	if err != nil {
		return sample{}, false
	}
	s.Value = v
	return s, true
}

func parseLabels(raw string, into map[string]string) bool {
	i := 0
	for i < len(raw) {
		for i < len(raw) && (raw[i] == ',' || raw[i] == ' ') {
			i++
		}
		if i >= len(raw) {
			return true
		}
		eq := strings.IndexByte(raw[i:], '=')
		if eq < 0 {
			return false
		}
		key := strings.TrimSpace(raw[i : i+eq])
		i += eq + 1
		if i >= len(raw) || raw[i] != '"' {
			return false
		}
		i++
		var b strings.Builder
		closed := false
		for i < len(raw) {
			c := raw[i]
			if c == '\\' && i+1 < len(raw) {
				switch raw[i+1] {
				case 'n':
					b.WriteByte('\n')
				case 't':
					b.WriteByte('\t')
				default:
					b.WriteByte(raw[i+1])
				}
				i += 2
				continue
			}
			if c == '"' {
				closed = true
				i++
				break
			}
			b.WriteByte(c)
			i++
		}
		if !closed {
			return false
		}
		into[key] = b.String()
	}
	return true
}

// statusName maps Kuma's numeric status gauge to a label.
func statusName(v float64) string {
	switch int(v) {
	case 0:
		return "down"
	case 1:
		return "up"
	case 2:
		return "pending"
	case 3:
		return "maintenance"
	default:
		return "unknown"
	}
}

// summarize turns raw metric samples into one record per monitor.
func summarize(samples []sample) ([]map[string]any, string) {
	type record struct {
		id        string
		fields    map[string]any
		uptime    map[string]float64
		hasUptime bool
		series    []map[string]any
	}
	order := make([]string, 0, 64)
	byID := map[string]*record{}
	appVersion := ""

	get := func(id string) *record {
		if r, ok := byID[id]; ok {
			return r
		}
		r := &record{id: id, fields: map[string]any{"id": id}, uptime: map[string]float64{}}
		byID[id] = r
		order = append(order, id)
		return r
	}

	for _, s := range samples {
		id := s.Labels["monitor_id"]
		if s.Name == "app_version" {
			if v, ok := s.Labels["version"]; ok && v != "" {
				appVersion = v
			}
			continue
		}
		if id == "" {
			continue
		}
		r := get(id)
		switch s.Name {
		case "monitor_status":
			r.fields["name"] = s.Labels["monitor_name"]
			r.fields["type"] = s.Labels["monitor_type"]
			r.fields["url"] = s.Labels["monitor_url"]
			if h := s.Labels["monitor_hostname"]; h != "" && h != "null" {
				r.fields["hostname"] = h
			}
			if p := s.Labels["monitor_port"]; p != "" && p != "null" {
				r.fields["port"] = p
			}
			r.fields["status_code"] = int(s.Value)
			r.fields["status"] = statusName(s.Value)
			r.series = append(r.series, map[string]any{
				"url": s.Labels["monitor_url"], "hostname": s.Labels["monitor_hostname"], "status": statusName(s.Value),
			})
		case "monitor_response_time":
			r.fields["response_time_ms"] = round(s.Value)
		case "monitor_response_time_seconds":
			if w := s.Labels["window"]; w != "" {
				m, _ := r.fields["response_time_by_window"].(map[string]float64)
				if m == nil {
					m = map[string]float64{}
					r.fields["response_time_by_window"] = m
				}
				m[w+"_ms"] = round(s.Value * 1000)
			}
		case "monitor_uptime_ratio":
			w := s.Labels["window"]
			if w == "" {
				w = "total"
			}
			r.uptime[w] = s.Value
		case "monitor_cert_days_remaining":
			r.fields["cert_days_remaining"] = round(s.Value)
		case "monitor_cert_is_valid":
			r.fields["cert_valid"] = s.Value == 1
		}
	}

	out := make([]map[string]any, 0, len(order))
	for _, id := range order {
		r := byID[id]
		if r.fields["name"] == nil {
			// Metrics without a monitor_status sample (e.g. only cert data) still carry a name label
			// from the other families; fill it from the first sample we saw.
			for _, s := range samples {
				if s.Labels["monitor_id"] == id {
					r.fields["name"] = s.Labels["monitor_name"]
					r.fields["type"] = s.Labels["monitor_type"]
					r.fields["url"] = s.Labels["monitor_url"]
					break
				}
			}
		}
		// Kuma keeps the old series when a monitor's labels (URL, hostname, …) change, so one
		// monitor can expose several statuses; the current one is not identifiable from /metrics.
		if len(r.series) > 1 {
			r.fields["stale_series"] = r.series
		}
		if len(r.uptime) > 0 {
			up := make(map[string]float64, len(r.uptime))
			for k, v := range r.uptime {
				up[k] = round(v * 100)
			}
			r.fields["uptime_percent"] = up
			r.hasUptime = true
		}
		out = append(out, r.fields)
	}

	sort.SliceStable(out, func(i, j int) bool {
		return toStr(out[i]["id"]) < toStr(out[j]["id"])
	})
	return out, appVersion
}

// round trims float noise for JSON output (3 decimals is plenty for ms/percent values).
func round(v float64) float64 {
	neg := v < 0
	if neg {
		v = -v
	}
	v = float64(int64(v*1000+0.5)) / 1000
	if neg {
		return -v
	}
	return v
}

func toStr(v any) string {
	s, _ := v.(string)
	return s
}
