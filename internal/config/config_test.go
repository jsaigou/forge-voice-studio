package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func load(t *testing.T, o Options) Config {
	t.Helper()
	c, err := Load(o)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestAFreshInstallIsUnconfiguredAndLocalOnly(t *testing.T) {
	c := load(t, Options{DataDir: t.TempDir()})
	if c.IsConfigured() || len(c.Nodes) != 0 {
		t.Fatalf("a fresh install must open Setup: %+v", c.Nodes)
	}
	if c.Provider != "qwen" || c.ListenAddr != "127.0.0.1:8090" || c.DefaultNode != DefaultNodeName {
		t.Fatalf("defaults: %+v", c)
	}
}

func TestMockNeedsDev(t *testing.T) {
	t.Setenv("VOICE_STUDIO_PROVIDER", "mock")
	if _, err := Load(Options{DataDir: t.TempDir()}); err == nil {
		t.Fatal("the mock provider without -dev must be refused")
	}
	if c := load(t, Options{DataDir: t.TempDir(), Dev: true}); c.Provider != "mock" {
		t.Fatalf("-dev: %q", c.Provider)
	}
}

func TestSavedSettingsSurviveARestart(t *testing.T) {
	dir := t.TempDir()
	c := load(t, Options{DataDir: dir})
	c.Nodes = []Node{{Name: "default", URL: "http://box:8082", Token: "t0k"}}
	if _, err := Save(c); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(filepath.Join(dir, "config.json")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("the file holds a token: %v %v", fi, err)
	}
	got := load(t, Options{DataDir: dir})
	n, ok := got.Node("default")
	if !ok || n.URL != "http://box:8082" || n.Token != "t0k" || n.FromEnv || got.DefaultNode != "default" {
		t.Fatalf("after restart: %+v", got)
	}
}

func TestTheEnvironmentWinsAndIsNotWrittenDown(t *testing.T) {
	dir := t.TempDir()
	if _, err := Save(Config{DataDir: dir, Nodes: []Node{{Name: "gpu", URL: "http://old:1", Token: "saved"}}}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VOICE_STUDIO_NODE_NAME", "gpu")
	t.Setenv("VOICE_STUDIO_NODE_URL", "http://new:2/")
	t.Setenv("VOICE_STUDIO_NODE_TOKEN", "from-env")
	c := load(t, Options{DataDir: dir})
	n, _ := c.Node("gpu")
	if n.URL != "http://new:2" || n.Token != "from-env" || !n.FromEnv || c.DefaultNode != "gpu" {
		t.Fatalf("env: %+v default %q", n, c.DefaultNode)
	}
	if _, err := Save(c); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "config.json"))
	if strings.Contains(string(b), "from-env") {
		t.Fatalf("an environment token was written to disk: %s", b)
	}
}

func TestASavedTokenDoesNotFollowAnEnvironmentAddress(t *testing.T) {
	dir := t.TempDir()
	if _, err := Save(Config{DataDir: dir, Nodes: []Node{{Name: "default", URL: "http://old:1", Token: "saved"}}}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VOICE_STUDIO_NODE_URL", "http://elsewhere:2")
	c := load(t, Options{DataDir: dir})
	if n, _ := c.Node("default"); n.Token != "" {
		t.Fatalf("token sent to a new address: %+v", n)
	}
}

func TestAnOldFullSavedFileOnlyContributesItsNodes(t *testing.T) {
	dir := t.TempDir()
	old := `{"listen_addr":":9999","provider":"mock","dev":true,"default_node":"gpu","nodes":[{"name":"gpu","url":"http://box:8082"}]}`
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	c := load(t, Options{DataDir: dir})
	if c.Provider != "qwen" || c.Dev || c.ListenAddr != "127.0.0.1:8090" || c.DefaultNode != "gpu" || !c.IsConfigured() {
		t.Fatalf("old file: %+v", c)
	}
}

func TestOldPerNodeVariablesAreNamed(t *testing.T) {
	got := IgnoredNodeVars([]string{"VOICE_STUDIO_BOX_URL=x", "VOICE_STUDIO_BOX_TOKEN=y", "VOICE_STUDIO_NODE_URL=z", "VOICE_STUDIO_FORGE_URL=f", "VOICE_STUDIO_EMPTY_URL=", "PATH=/"})
	if len(got) != 2 || got[0] != "VOICE_STUDIO_BOX_URL" || got[1] != "VOICE_STUDIO_BOX_TOKEN" {
		t.Fatalf("%v", got)
	}
}
