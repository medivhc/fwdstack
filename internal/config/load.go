package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

// maxConfigBytes bounds configuration files so a malformed or hostile file
// cannot exhaust memory before validation runs.
const maxConfigBytes = 4 << 20

// Load reads, normalizes and validates a YAML configuration file. YAML is used
// because it is the deployed format in docs/DEPLOYMENT.md; JSON documents are
// accepted too because YAML 1.2 is a superset.
func Load(path string) (Config, error) {
	if strings.TrimSpace(path) == "" {
		return Config{}, errors.New("config: path must not be empty")
	}
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return Config{}, fmt.Errorf("config %s: no such file or directory: %w", path, err)
		}
		return Config{}, fmt.Errorf("config %s: %w", path, err)
	}
	if info.IsDir() {
		return Config{}, fmt.Errorf("config %s: is a directory", path)
	}
	if info.Size() > maxConfigBytes {
		return Config{}, fmt.Errorf("config %s: file is %d bytes, limit is %d", path, info.Size(), maxConfigBytes)
	}

	// Read through a limit rather than relying on Stat size alone: a special
	// file (pipe, procfs entry) or a file that grows between Stat and Read
	// must not be able to exhaust memory before Parse sees it.
	f, err := os.Open(path)
	if err != nil {
		return Config{}, fmt.Errorf("config %s: %w", path, err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxConfigBytes+1))
	if err != nil {
		return Config{}, fmt.Errorf("config %s: %w", path, err)
	}
	if len(data) > maxConfigBytes {
		return Config{}, fmt.Errorf("config %s: file exceeds limit of %d bytes", path, maxConfigBytes)
	}
	cfg, err := Parse(data)
	if err != nil {
		return Config{}, fmt.Errorf("config %s: %w", path, err)
	}
	return cfg, nil
}

// Parse decodes, normalizes and validates a configuration document. Fields
// omitted from the document keep their Default values. Unknown fields and
// multiple YAML documents are rejected.
func Parse(data []byte) (Config, error) {
	if len(data) > maxConfigBytes {
		return Config{}, fmt.Errorf("parse: document is %d bytes, limit is %d", len(data), maxConfigBytes)
	}
	cfg := Default()
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)

	if err := dec.Decode(&cfg); err != nil {
		if errors.Is(err, io.EOF) {
			// An empty file (or only comments) means "all defaults".
			return finish(cfg)
		}
		return Config{}, fmt.Errorf("parse: %w", err)
	}

	var trailing yaml.Node
	if err := dec.Decode(&trailing); err != io.EOF {
		if err == nil {
			return Config{}, errors.New("parse: multiple YAML documents are not supported")
		}
		return Config{}, fmt.Errorf("parse: %w", err)
	}

	return finish(cfg)
}

func finish(cfg Config) (Config, error) {
	cfg = cfg.normalized()
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// Marshal returns the effective configuration as YAML.
func Marshal(cfg Config) ([]byte, error) {
	return yaml.Marshal(cfg)
}

// Write writes the effective configuration as YAML to w.
func Write(w io.Writer, cfg Config) error {
	enc := yaml.NewEncoder(w)
	enc.SetIndent(2)
	if err := enc.Encode(cfg); err != nil {
		return err
	}
	return enc.Close()
}

// normalized fills in defaults that are safe to derive from an omitted value
// and lower-cases enum-like fields so validation and downstream consumers see a
// single spelling.
func (c Config) normalized() Config {
	c.LogLevel = normalizeLogLevel(c.LogLevel)
	c.TracePath = strings.TrimSpace(c.TracePath)
	c.Metrics.Listen = strings.TrimSpace(c.Metrics.Listen)
	if c.Metrics.Listen == "" {
		c.Metrics.Listen = DefaultMetricsListen
	}

	c.NAT.Mode = strings.ToLower(strings.TrimSpace(c.NAT.Mode))
	if c.NAT.Mode == "" {
		c.NAT.Mode = "endpoint-dependent"
	}
	if c.NAT.PortMin == 0 {
		c.NAT.PortMin = 1024
	}
	if c.NAT.PortMax == 0 {
		c.NAT.PortMax = 65535
	}
	for i := range c.NAT.SNAT {
		c.NAT.SNAT[i].Iface = strings.TrimSpace(c.NAT.SNAT[i].Iface)
		c.NAT.SNAT[i].Source = strings.TrimSpace(c.NAT.SNAT[i].Source)
		c.NAT.SNAT[i].To = strings.TrimSpace(c.NAT.SNAT[i].To)
	}
	for i := range c.NAT.DNAT {
		c.NAT.DNAT[i].Iface = strings.TrimSpace(c.NAT.DNAT[i].Iface)
		c.NAT.DNAT[i].Proto = strings.ToLower(strings.TrimSpace(c.NAT.DNAT[i].Proto))
		if c.NAT.DNAT[i].Proto == "" {
			c.NAT.DNAT[i].Proto = "tcp"
		}
		c.NAT.DNAT[i].Dest = strings.TrimSpace(c.NAT.DNAT[i].Dest)
		c.NAT.DNAT[i].To = strings.TrimSpace(c.NAT.DNAT[i].To)
	}

	c.TCP.Congestion = strings.ToLower(strings.TrimSpace(c.TCP.Congestion))
	if c.TCP.Congestion == "" {
		c.TCP.Congestion = "cubic"
	}
	if c.TCP.ConnRate > 0 && c.TCP.ConnBurst == 0 {
		c.TCP.ConnBurst = c.TCP.ConnRate
	}
	if c.ICMP.Rate > 0 && c.ICMP.Burst == 0 {
		c.ICMP.Burst = c.ICMP.Rate
	}

	for i := range c.Ifaces {
		c.Ifaces[i].Name = strings.TrimSpace(c.Ifaces[i].Name)
		c.Ifaces[i].Queue = strings.ToLower(strings.TrimSpace(c.Ifaces[i].Queue))
		for j := range c.Ifaces[i].Addrs {
			c.Ifaces[i].Addrs[j] = strings.TrimSpace(c.Ifaces[i].Addrs[j])
		}
		if len(c.Ifaces[i].Addrs) == 0 {
			// Write emits an empty sequence for non-omitempty slices; keep an
			// omitted sequence and an explicit empty one identical so
			// Write -> Parse is a fixed point.
			c.Ifaces[i].Addrs = nil
		}
		if c.Ifaces[i].MTU == 0 {
			c.Ifaces[i].MTU = DefaultMTU
		}
	}
	for i := range c.Routes {
		c.Routes[i].Dst = strings.TrimSpace(c.Routes[i].Dst)
		c.Routes[i].Gateway = strings.TrimSpace(c.Routes[i].Gateway)
		c.Routes[i].Iface = strings.TrimSpace(c.Routes[i].Iface)
	}
	for i := range c.Queues {
		c.Queues[i].Kind = strings.ToLower(strings.TrimSpace(c.Queues[i].Kind))
		if c.Queues[i].Limit == 0 {
			c.Queues[i].Limit = DefaultQueueLimit
		}
		if len(c.Queues[i].Raw) == 0 {
			c.Queues[i].Raw = nil
		}
	}
	for i := range c.PortMap {
		c.PortMap[i].ID = strings.TrimSpace(c.PortMap[i].ID)
		c.PortMap[i].Direction = strings.ToUpper(strings.TrimSpace(c.PortMap[i].Direction))
		c.PortMap[i].Proto = strings.ToLower(strings.TrimSpace(c.PortMap[i].Proto))
		if c.PortMap[i].Proto == "" {
			c.PortMap[i].Proto = "tcp"
		}
		c.PortMap[i].Bind = strings.TrimSpace(c.PortMap[i].Bind)
		c.PortMap[i].Target = strings.TrimSpace(c.PortMap[i].Target)
	}

	// Keep empty slices canonical so Write/Parse round trips are stable.
	if len(c.Ifaces) == 0 {
		c.Ifaces = nil
	}
	if len(c.Routes) == 0 {
		c.Routes = nil
	}
	if len(c.NAT.SNAT) == 0 {
		c.NAT.SNAT = nil
	}
	if len(c.NAT.DNAT) == 0 {
		c.NAT.DNAT = nil
	}
	if len(c.Queues) == 0 {
		c.Queues = nil
	}
	if len(c.PortMap) == 0 {
		c.PortMap = nil
	}

	return c
}

func normalizeLogLevel(level string) string {
	level = strings.ToLower(strings.TrimSpace(level))
	if level == "" {
		return "info"
	}
	if level == "warning" {
		return "warn"
	}
	return level
}
