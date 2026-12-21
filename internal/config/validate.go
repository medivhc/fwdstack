package config

import (
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"unicode"
)

// ValidationError reports every problem found in a configuration so an
// operator can fix them in one pass instead of one error at a time.
type ValidationError struct {
	Problems []string
}

func (e *ValidationError) Error() string {
	return "invalid configuration:\n  - " + strings.Join(e.Problems, "\n  - ")
}

// Validate checks the configuration for internal consistency. It does not
// mutate the configuration; Load normalizes first and then validates.
func (c Config) Validate() error {
	var problems []string
	problem := func(format string, args ...any) {
		problems = append(problems, fmt.Sprintf(format, args...))
	}

	parsePrefix := func(field, raw string) (netip.Prefix, bool) {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			problem("%s: must not be empty", field)
			return netip.Prefix{}, false
		}
		p, err := netip.ParsePrefix(raw)
		if err != nil {
			problem("%s: invalid prefix %q: %v", field, raw, err)
			return netip.Prefix{}, false
		}
		return p, true
	}
	parseAddr := func(field, raw string) (netip.Addr, bool) {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			problem("%s: must not be empty", field)
			return netip.Addr{}, false
		}
		a, err := netip.ParseAddr(raw)
		if err != nil {
			problem("%s: invalid address %q: %v", field, raw, err)
			return netip.Addr{}, false
		}
		return a, true
	}
	parseAddrPort := func(field, raw string) (netip.AddrPort, bool) {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			problem("%s: must not be empty", field)
			return netip.AddrPort{}, false
		}
		ap, err := netip.ParseAddrPort(raw)
		if err != nil {
			problem("%s: invalid address:port %q: %v", field, raw, err)
			return netip.AddrPort{}, false
		}
		return ap, true
	}

	switch strings.ToLower(strings.TrimSpace(c.LogLevel)) {
	case "", "debug", "info", "warn", "warning", "error":
	default:
		problem("log_level: unsupported level %q (want debug, info, warn or error)", c.LogLevel)
	}
	if strings.ContainsRune(c.TracePath, '\x00') {
		problem("trace_path: must not contain NUL")
	}
	validateListenAddr(problem, "metrics.listen", c.Metrics.Listen)

	ifaceNames := make(map[string]int, len(c.Ifaces))
	for i, iface := range c.Ifaces {
		field := fmt.Sprintf("ifaces[%d]", i)
		name := strings.TrimSpace(iface.Name)
		switch {
		case name == "":
			problem("%s.name: must not be empty", field)
		case len(name) > 15:
			problem("%s.name: %q is longer than 15 bytes", field, name)
		case strings.ContainsAny(name, "/:") || strings.IndexFunc(name, unicode.IsSpace) >= 0:
			problem("%s.name: %q contains an invalid character", field, name)
		default:
			if prev, ok := ifaceNames[name]; ok {
				problem("%s.name: duplicate interface %q (also ifaces[%d])", field, name, prev)
			} else {
				ifaceNames[name] = i
			}
		}
		if iface.MTU != 0 && (iface.MTU < MinMTU || iface.MTU > MaxMTU) {
			problem("%s.mtu: %d is outside %d..%d", field, iface.MTU, MinMTU, MaxMTU)
		}
		for j, addr := range iface.Addrs {
			addr = strings.TrimSpace(addr)
			if addr == "" {
				problem("%s.addrs[%d]: must not be empty", field, j)
				continue
			}
			if _, err := netip.ParsePrefix(addr); err != nil {
				problem("%s.addrs[%d]: invalid prefix %q: %v", field, j, addr, err)
			}
		}
		kind := strings.ToLower(strings.TrimSpace(iface.Queue))
		if kind != "" && !knownQueueKind(kind) {
			problem("%s.queue: unsupported queue kind %q (want fifo, shaper, fair, prio or tuncake)", field, iface.Queue)
		}
	}

	for i, route := range c.Routes {
		field := fmt.Sprintf("routes[%d]", i)
		dst, dstOK := parsePrefix(field+".dst", route.Dst)
		if strings.TrimSpace(route.Gateway) != "" {
			gw, gwOK := parseAddr(field+".gateway", route.Gateway)
			if dstOK && gwOK && dst.Addr().Is4() != gw.Is4() {
				problem("%s.gateway: address family does not match dst %q", field, route.Dst)
			}
		}
		if strings.TrimSpace(route.Iface) == "" {
			problem("%s.iface: must not be empty", field)
		} else if len(ifaceNames) > 0 {
			if _, ok := ifaceNames[strings.TrimSpace(route.Iface)]; !ok {
				problem("%s.iface: unknown interface %q", field, route.Iface)
			}
		}
		if route.Metric < 0 {
			problem("%s.metric: must be >= 0", field)
		}
	}

	if c.Conntrack.MaxEntries <= 0 {
		problem("conntrack.max_entries: must be > 0")
	}
	if c.Conntrack.Buckets < 0 {
		problem("conntrack.buckets: must be >= 0")
	}
	if c.Conntrack.GCInterval <= 0 {
		problem("conntrack.gc_interval: must be > 0")
	}
	if c.Conntrack.EstablishedTimeout <= 0 {
		problem("conntrack.established_timeout: must be > 0")
	}

	switch strings.ToLower(strings.TrimSpace(c.NAT.Mode)) {
	case "", "endpoint-dependent", "endpoint-independent":
	default:
		problem("nat.mode: unsupported mode %q (want endpoint-dependent or endpoint-independent)", c.NAT.Mode)
	}
	if c.NAT.PortMin == 0 || c.NAT.PortMax == 0 {
		problem("nat.port_min and nat.port_max: must be in 1..65535")
	} else if c.NAT.PortMin > c.NAT.PortMax {
		problem("nat.port_min: %d is greater than nat.port_max %d", c.NAT.PortMin, c.NAT.PortMax)
	}
	for i, rule := range c.NAT.SNAT {
		field := fmt.Sprintf("nat.snat[%d]", i)
		src, srcOK := parsePrefix(field+".source", rule.Source)
		if srcOK && !src.Addr().Is4() {
			problem("%s.source: NAT44 requires an IPv4 source prefix", field)
		}
		if strings.TrimSpace(rule.To) != "" {
			to, ok := parseAddr(field+".to", rule.To)
			if ok && !to.Is4() {
				problem("%s.to: NAT44 requires an IPv4 address", field)
			} else if ok && to.IsUnspecified() {
				problem("%s.to: must not be the unspecified address 0.0.0.0 (leave empty to use the egress interface address)", field)
			}
		}
		checkIfaceRef(problem, ifaceNames, field+".iface", rule.Iface)
	}
	dnatKeys := make(map[string]int, len(c.NAT.DNAT))
	for i, rule := range c.NAT.DNAT {
		field := fmt.Sprintf("nat.dnat[%d]", i)
		proto := strings.ToLower(strings.TrimSpace(rule.Proto))
		if proto == "" {
			proto = "tcp"
		}
		if proto != "tcp" && proto != "udp" {
			problem("%s.proto: unsupported protocol %q (want tcp or udp)", field, rule.Proto)
		}
		dest, destOK := parseAddrPort(field+".dest", rule.Dest)
		if destOK && !dest.Addr().Is4() {
			problem("%s.dest: NAT44 requires an IPv4 address", field)
		} else if destOK {
			if dest.Addr().IsUnspecified() {
				problem("%s.dest: must not be the unspecified address 0.0.0.0", field)
			}
			if dest.Port() == 0 {
				problem("%s.dest: port must not be 0", field)
			}
		}
		to, toOK := parseAddrPort(field+".to", rule.To)
		if toOK && !to.Addr().Is4() {
			problem("%s.to: NAT44 requires an IPv4 address", field)
		} else if toOK {
			if to.Addr().IsUnspecified() {
				problem("%s.to: must not be the unspecified address 0.0.0.0", field)
			}
			if to.Port() == 0 {
				problem("%s.to: port must not be 0", field)
			}
		}
		checkIfaceRef(problem, ifaceNames, field+".iface", rule.Iface)
		if destOK && toOK {
			key := fmt.Sprintf("%s/%s/%s", strings.ToLower(strings.TrimSpace(rule.Iface)), proto, dest)
			if prev, ok := dnatKeys[key]; ok {
				problem("%s.dest: duplicate DNAT rule for %s %s (also nat.dnat[%d])", field, proto, dest, prev)
			} else {
				dnatKeys[key] = i
			}
		}
	}

	if c.ICMP.Rate < 0 {
		problem("icmp.rate: must be >= 0")
	}
	if c.ICMP.Burst < 0 {
		problem("icmp.burst: must be >= 0")
	}
	if c.ICMP.Burst > 0 && c.ICMP.Rate == 0 {
		problem("icmp.burst: requires icmp.rate > 0")
	}

	if c.TCP.MaxConns <= 0 {
		problem("tcp.max_conns: must be > 0")
	}
	if c.TCP.RecvBuffer < 0 {
		problem("tcp.recv_buffer: must be >= 0")
	}
	if c.TCP.SendBuffer < 0 {
		problem("tcp.send_buffer: must be >= 0")
	}
	switch strings.ToLower(strings.TrimSpace(c.TCP.Congestion)) {
	case "", "cubic", "reno":
	default:
		problem("tcp.congestion: unsupported algorithm %q (want cubic or reno)", c.TCP.Congestion)
	}
	if c.TCP.IdleTimeout <= 0 {
		problem("tcp.idle_timeout: must be > 0")
	}
	if c.TCP.ShutdownGrace <= 0 {
		problem("tcp.shutdown_grace: must be > 0")
	}
	if c.TCP.MaxConnsPerListener < 0 {
		problem("tcp.max_conns_per_listener: must be >= 0")
	} else if c.TCP.MaxConnsPerListener > 0 && c.TCP.MaxConns > 0 && c.TCP.MaxConnsPerListener > c.TCP.MaxConns {
		problem("tcp.max_conns_per_listener: %d exceeds tcp.max_conns %d", c.TCP.MaxConnsPerListener, c.TCP.MaxConns)
	}
	if c.TCP.ConnRate < 0 {
		problem("tcp.conn_rate: must be >= 0")
	}
	if c.TCP.ConnBurst < 0 {
		problem("tcp.conn_burst: must be >= 0")
	}
	if c.TCP.ConnBurst > 0 && c.TCP.ConnRate == 0 {
		problem("tcp.conn_burst: requires tcp.conn_rate > 0")
	}

	queueIfaces := make(map[int]int, len(c.Queues))
	for i, q := range c.Queues {
		field := fmt.Sprintf("queues[%d]", i)
		if q.Iface < 0 {
			problem("%s.iface: must be >= 0", field)
		} else {
			if len(c.Ifaces) > 0 && q.Iface >= len(c.Ifaces) {
				problem("%s.iface: %d is out of range for %d interfaces", field, q.Iface, len(c.Ifaces))
			}
			if prev, ok := queueIfaces[q.Iface]; ok {
				problem("%s.iface: duplicate queue for interface %d (also queues[%d])", field, q.Iface, prev)
			} else {
				queueIfaces[q.Iface] = i
			}
		}
		kind := strings.ToLower(strings.TrimSpace(q.Kind))
		if kind == "" {
			problem("%s.kind: must not be empty", field)
		} else if !knownQueueKind(kind) {
			problem("%s.kind: unsupported queue kind %q (want fifo, shaper, fair, prio or tuncake)", field, q.Kind)
		}
		if q.Limit < 0 {
			problem("%s.limit: must be >= 0", field)
		}
		for key := range q.Raw {
			if strings.TrimSpace(key) == "" {
				problem("%s.raw: empty parameter name", field)
			}
		}
	}

	portIDs := make(map[string]int, len(c.PortMap))
	portBinds := make(map[string]int, len(c.PortMap))
	for i, pm := range c.PortMap {
		field := fmt.Sprintf("port_map[%d]", i)
		id := strings.TrimSpace(pm.ID)
		if id == "" {
			problem("%s.id: must not be empty", field)
		} else if prev, ok := portIDs[id]; ok {
			problem("%s.id: duplicate mapping id %q (also port_map[%d])", field, id, prev)
		} else {
			portIDs[id] = i
		}
		dir := strings.ToUpper(strings.TrimSpace(pm.Direction))
		if dir != "L" && dir != "R" {
			problem("%s.direction: unsupported direction %q (want L or R)", field, pm.Direction)
		}
		proto := strings.ToLower(strings.TrimSpace(pm.Proto))
		if proto == "" {
			proto = "tcp"
		}
		if proto != "tcp" {
			problem("%s.proto: unsupported protocol %q (only tcp is supported)", field, pm.Proto)
		}
		if bind, ok := parseAddrPort(field+".bind", pm.Bind); ok {
			if bind.Port() == 0 {
				problem("%s.bind: port must not be 0", field)
			}
			// Match the runtime normalization: IPv4-mapped IPv6 addresses are
			// unmapped before duplicate detection so equivalent binds fail
			// preflight instead of only at startup.
			bind = netip.AddrPortFrom(bind.Addr().Unmap(), bind.Port())
			key := dir + "/" + bind.String()
			if prev, ok := portBinds[key]; ok {
				problem("%s.bind: duplicate bind %s (also port_map[%d])", field, bind, prev)
			} else {
				portBinds[key] = i
			}
		}
		validateTarget(problem, field+".target", pm.Target)
		if pm.IdleTimeout < 0 {
			problem("%s.idle_timeout: must be >= 0", field)
		}
		if pm.MaxConns < 0 {
			problem("%s.max_conns: must be >= 0", field)
		}
	}

	if len(problems) > 0 {
		return &ValidationError{Problems: problems}
	}
	return nil
}

// validateListenAddr checks a host:port TCP listen address. The host may be
// empty (all interfaces) or a name/IP literal; the port must be in 1..65535.
func validateListenAddr(problem func(string, ...any), field, raw string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		problem("%s: must not be empty", field)
		return
	}
	if strings.ContainsRune(raw, '\x00') {
		problem("%s: must not contain NUL", field)
		return
	}
	host, port, err := net.SplitHostPort(raw)
	if err != nil {
		problem("%s: invalid listen address %q: %v", field, raw, err)
		return
	}
	if strings.IndexFunc(host, unicode.IsSpace) >= 0 {
		problem("%s: host %q contains whitespace", field, host)
	} else if len(host) > 253 {
		problem("%s: host is longer than 253 bytes", field)
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		problem("%s: invalid port %q (want 1..65535)", field, port)
	}
}

func checkIfaceRef(problem func(string, ...any), names map[string]int, field, iface string) {
	iface = strings.TrimSpace(iface)
	if iface == "" {
		return
	}
	if len(names) == 0 {
		return
	}
	if _, ok := names[iface]; !ok {
		problem("%s: unknown interface %q", field, iface)
	}
}

func knownQueueKind(kind string) bool {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "fifo", "shaper", "fair", "prio", "tuncake":
		return true
	default:
		return false
	}
}

func validateTarget(problem func(string, ...any), field, target string) {
	target = strings.TrimSpace(target)
	if target == "" {
		problem("%s: must not be empty", field)
		return
	}
	host, port, err := net.SplitHostPort(target)
	if err != nil {
		problem("%s: invalid host:port %q: %v", field, target, err)
		return
	}
	if host == "" {
		problem("%s: host must not be empty", field)
	}
	if strings.IndexFunc(host, unicode.IsSpace) >= 0 {
		problem("%s: host %q contains whitespace", field, host)
	} else if len(host) > 253 {
		problem("%s: host is longer than 253 bytes", field)
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		problem("%s: invalid port %q (want 1..65535)", field, port)
	}
}
