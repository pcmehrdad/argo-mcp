package mikrotik_test

import (
	"strings"
	"testing"

	"github.com/pcmehrdad/argo-mcp/internal/mikrotik"
)

func TestResolveCommand_AutoPrint(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"/ip/arp", "/ip/arp/print"},
		{"ip/arp", "/ip/arp/print"},
		{"/ip/arp/", "/ip/arp/print"},
		{"/ip//arp", "/ip/arp/print"},
		{"/ip/arp/print", "/ip/arp/print"},
		{"/ping", "/ping"},
		{"/tool/traceroute", "/tool/traceroute"},
		{"/interface/monitor-traffic", "/interface/monitor-traffic"},
		{"/system/resource/print", "/system/resource/print"},
	}
	for _, tc := range cases {
		got := mikrotik.ResolveCommand(tc.in)
		if got != tc.want {
			t.Fatalf("ResolveCommand(%q)=%q want %q", tc.in, got, tc.want)
		}
	}
}

func TestNormalizeWords_Catastrophic(t *testing.T) {
	for _, cmd := range []string{"/system/reboot", "/reboot", "reboot", "/system/shutdown", "/system/reset-configuration"} {
		_, err := mikrotik.NormalizeWords(cmd, nil)
		if err == nil || !strings.Contains(err.Error(), "Refused catastrophic command") {
			t.Fatalf("expected catastrophic refusal for %q, got %v", cmd, err)
		}
	}
}

func TestPrepareWords_Pipeline(t *testing.T) {
	words, err := mikrotik.PrepareWords("/ip/arp", []string{"=.proplist=address"}, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(words) != 2 || words[0] != "/ip/arp/print" || words[1] != "=.proplist=address" {
		t.Fatalf("unexpected words: %#v", words)
	}

	words, err = mikrotik.PrepareWords("/ip/arp", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if words[0] != "/ip/arp" {
		t.Fatalf("autoPrint=false must keep raw command, got %#v", words)
	}
}
