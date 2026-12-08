package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Node struct {
	Name     string        `json:"name"`
	URL      string        `json:"url"`
	Token    string        `json:"token,omitempty"`
	Timeout  time.Duration `json:"-"`
	TimeoutS int           `json:"timeout_s,omitempty"`
	FromEnv  bool          `json:"-"`
}

type Config struct {
	ListenAddr   string   `json:"listen_addr"`
	DataDir      string   `json:"data_dir"`
	Provider     string   `json:"provider"`
	Nodes        []Node   `json:"nodes"`
	DefaultNode  string   `json:"default_node"`
	AlignerURL   string   `json:"aligner_url"`
	AlignerModel string   `json:"aligner_model,omitempty"`
	ForgeURL     string   `json:"forge_url,omitempty"`
	AllowedHosts []string `json:"allowed_hosts,omitempty"`
	Dev          bool     `json:"dev"`
}

const (
	DefaultNodeName = "default"
	savedFile       = "config.json"
	defaultTimeoutS = 1800
)

func defaults() Config {
	return Config{
		ListenAddr:  "127.0.0.1:8090",
		DataDir:     "./data",
		Provider:    "qwen",
		DefaultNode: DefaultNodeName,
	}
}

type Options struct {
	File    string
	Listen  string
	DataDir string
	Dev     bool
}

func Load(o Options) (Config, error) {
	c := defaults()
	if o.File != "" {
		b, err := os.ReadFile(o.File)
		if err != nil {
			return c, fmt.Errorf("read config: %w", err)
		}
		if err := json.Unmarshal(b, &c); err != nil {
			return c, fmt.Errorf("parse config: %w", err)
		}
	}
	if v := os.Getenv("VOICE_STUDIO_DATA_DIR"); v != "" {
		c.DataDir = v
	}
	if o.DataDir != "" {
		c.DataDir = o.DataDir
	}
	if err := applySaved(&c); err != nil {
		return c, err
	}
	applyEnv(&c)
	if o.DataDir != "" {
		c.DataDir = o.DataDir
	}
	if o.Listen != "" {
		c.ListenAddr = o.Listen
	}
	if o.Dev {
		c.Dev = true
	}
	if c.Dev {
		c.Provider = "mock"
	}
	c.normalize()
	switch {
	case c.Provider == "mock" && !c.Dev:
		return c, errors.New("the mock provider only plays test tones: use it with -dev, or set the provider to qwen")
	case c.Provider != "mock" && c.Provider != "qwen":
		return c, fmt.Errorf("unknown provider %q", c.Provider)
	}
	return c, nil
}

type saved struct {
	Nodes       []Node `json:"nodes"`
	DefaultNode string `json:"default_node,omitempty"`
}

func applySaved(c *Config) error {
	b, err := os.ReadFile(filepath.Join(c.DataDir, savedFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read saved settings: %w", err)
	}
	var s saved
	if err := json.Unmarshal(b, &s); err != nil {
		return fmt.Errorf("parse saved settings: %w", err)
	}
	for _, n := range s.Nodes {
		if n.Name == "" || n.URL == "" {
			continue
		}
		upsert(c, n)
	}
	if s.DefaultNode != "" {
		c.DefaultNode = s.DefaultNode
	}
	return nil
}

func Save(c Config) (string, error) {
	s := saved{DefaultNode: c.DefaultNode, Nodes: []Node{}}
	for _, n := range c.Nodes {
		if !n.FromEnv && n.URL != "" {
			s.Nodes = append(s.Nodes, n)
		}
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return "", err
	}
	path := filepath.Join(c.DataDir, savedFile)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return "", err
	}
	return path, os.Rename(tmp, path)
}

func applyEnv(c *Config) {
	set := func(dst *string, key string) {
		if v := os.Getenv(key); v != "" {
			*dst = v
		}
	}
	set(&c.ListenAddr, "VOICE_STUDIO_LISTEN")
	set(&c.Provider, "VOICE_STUDIO_PROVIDER")
	set(&c.ForgeURL, "VOICE_STUDIO_FORGE_URL")
	set(&c.AlignerURL, "VOICE_STUDIO_ALIGNER_URL")
	set(&c.AlignerModel, "VOICE_STUDIO_ALIGNER_MODEL")
	if v := os.Getenv("VOICE_STUDIO_DEV"); v != "" {
		c.Dev, _ = strconv.ParseBool(v)
	}
	if v := os.Getenv("VOICE_STUDIO_ALLOWED_HOSTS"); v != "" {
		c.AllowedHosts = strings.Split(v, ",")
	}
	if url := os.Getenv("VOICE_STUDIO_NODE_URL"); url != "" {
		name := os.Getenv("VOICE_STUDIO_NODE_NAME")
		if name == "" {
			name = DefaultNodeName
		}
		n := Node{Name: name, URL: url, Token: os.Getenv("VOICE_STUDIO_NODE_TOKEN"), FromEnv: true}
		if old, ok := c.Node(name); ok && n.Token == "" && old.URL == url {
			n.Token = old.Token
		}
		upsert(c, n)
		c.DefaultNode = name
	}
	set(&c.DefaultNode, "VOICE_STUDIO_DEFAULT_NODE")
}

var perNodeVar = regexp.MustCompile(`^VOICE_STUDIO_[A-Z0-9]+_(URL|TOKEN)$`)

func IgnoredNodeVars(environ []string) []string {
	read := map[string]bool{
		"VOICE_STUDIO_NODE_URL": true, "VOICE_STUDIO_NODE_TOKEN": true,
		"VOICE_STUDIO_FORGE_URL": true, "VOICE_STUDIO_ALIGNER_URL": true,
	}
	var out []string
	for _, kv := range environ {
		key, value, _ := strings.Cut(kv, "=")
		if value != "" && perNodeVar.MatchString(key) && !read[key] {
			out = append(out, key)
		}
	}
	return out
}

func upsert(c *Config, n Node) {
	for i := range c.Nodes {
		if strings.EqualFold(c.Nodes[i].Name, n.Name) {
			if n.TimeoutS == 0 {
				n.TimeoutS = c.Nodes[i].TimeoutS
			}
			c.Nodes[i] = n
			return
		}
	}
	c.Nodes = append(c.Nodes, n)
}

func (c *Config) normalize() {
	for i := range c.Nodes {
		c.Nodes[i].URL = strings.TrimRight(strings.TrimSpace(c.Nodes[i].URL), "/")
		if c.Nodes[i].TimeoutS == 0 {
			c.Nodes[i].TimeoutS = defaultTimeoutS
		}
		c.Nodes[i].Timeout = time.Duration(c.Nodes[i].TimeoutS) * time.Second
	}
	if c.DefaultNode == "" {
		c.DefaultNode = DefaultNodeName
	}
	if n, ok := c.Node(c.DefaultNode); !ok || n.URL == "" {
		if u := c.UsableNodes(); len(u) > 0 {
			c.DefaultNode = u[0].Name
		}
	}
	hosts := c.AllowedHosts[:0:0]
	for _, h := range c.AllowedHosts {
		if h = strings.ToLower(strings.TrimSpace(h)); h != "" {
			hosts = append(hosts, h)
		}
	}
	c.AllowedHosts = hosts
}

func (c *Config) Node(name string) (Node, bool) {
	for _, n := range c.Nodes {
		if strings.EqualFold(n.Name, name) {
			return n, true
		}
	}
	return Node{}, false
}

func (c *Config) UsableNodes() []Node {
	out := []Node{}
	for _, n := range c.Nodes {
		if n.URL != "" {
			out = append(out, n)
		}
	}
	return out
}

func (c *Config) IsConfigured() bool { return len(c.UsableNodes()) > 0 }

func (c Config) clone() Config {
	c.Nodes = append([]Node(nil), c.Nodes...)
	c.AllowedHosts = append([]string(nil), c.AllowedHosts...)
	return c
}

type Live struct {
	mu sync.RWMutex
	c  Config
}

func NewLive(c Config) *Live {
	c = c.clone()
	c.normalize()
	return &Live{c: c}
}

func (l *Live) Get() Config {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.c.clone()
}

func (l *Live) Node(name string) (Node, bool) {
	c := l.Get()
	return c.Node(name)
}

func (l *Live) Update(change func(*Config) error) (Config, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	next := l.c.clone()
	if err := change(&next); err != nil {
		return l.c.clone(), err
	}
	next.normalize()
	l.c = next
	return next.clone(), nil
}
