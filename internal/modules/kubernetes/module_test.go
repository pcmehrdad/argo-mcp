package kubernetes

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeFile(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestResolvePath(t *testing.T) {
	cases := []struct{ configFile, ref, want string }{
		{"/etc/mcp/kubernetes/k8s.yaml", "k8s.kubeconfig", "/etc/mcp/kubernetes/k8s.kubeconfig"},
		{"/etc/mcp/kubernetes/k8s.yaml", "  ", ""},
		{"/etc/mcp/kubernetes/k8s.yaml", "/abs/kubeconfig", "/abs/kubeconfig"},
	}
	for _, c := range cases {
		if got := resolvePath(c.configFile, c.ref); got != c.want {
			t.Fatalf("resolvePath(%q, %q) = %q, want %q", c.configFile, c.ref, got, c.want)
		}
	}
}

func TestLoadAll_RelativeKubeconfigAndFilters(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "k8s-home.kubeconfig", "apiVersion: v1\nkind: Config\n")
	writeFile(t, dir, "a-valid.yaml", "id: k8s-home\nkubeconfig: k8s-home.kubeconfig\n")
	writeFile(t, dir, "b-insecure.yaml", "id: k8s-lab\nkubeConfig: k8s-home.kubeconfig\ntlsInsecure: true\ncontext: lab\n")
	writeFile(t, dir, "c-missing.yaml", "id: k8s-gone\nkubeconfig: missing.kubeconfig\n")
	writeFile(t, dir, "d-template.example.yaml", "id: k8s-example\nkubeconfig: x.kubeconfig\n")
	writeFile(t, dir, "e-disabled.yaml", "id: k8s-off\nenabled: false\nkubeconfig: k8s-home.kubeconfig\n")
	writeFile(t, dir, "f-nopath.yaml", "id: k8s-nopath\n")
	writeFile(t, dir, "g-duplicate.yaml", "id: k8s-home\nkubeconfig: k8s-home.kubeconfig\nnamespace: dup\n")

	got, err := loadAll(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("want 2, got %d: %+v", len(got), got)
	}
	byID := map[string]Credentials{}
	for _, c := range got {
		byID[c.ID] = c
	}
	home := byID["k8s-home"]
	if home.KubeconfigPath != filepath.Join(dir, "k8s-home.kubeconfig") {
		t.Fatalf("relative kubeconfig not resolved: %q", home.KubeconfigPath)
	}
	if home.Namespace != "" {
		t.Fatalf("duplicate must keep the first file, got namespace %q", home.Namespace)
	}
	if home.Insecure {
		t.Fatal("default insecure must be false")
	}
	if home.Timeout != 60*time.Second {
		t.Fatalf("default timeout = %v", home.Timeout)
	}
	lab := byID["k8s-lab"]
	if !lab.Insecure || lab.Context != "lab" {
		t.Fatalf("%+v", lab)
	}
}

func TestListPublic_ExposesOnlyBasename(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "kubernetes")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, dir, "k8s-home.kubeconfig", "apiVersion: v1\n")
	writeFile(t, dir, "x.yaml", "id: k8s-home\nkubeconfig: k8s-home.kubeconfig\n")
	Init(root)

	list, err := ListPublic()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Kubeconfig != "k8s-home.kubeconfig" {
		t.Fatalf("must expose basename only: %+v", list)
	}
}
