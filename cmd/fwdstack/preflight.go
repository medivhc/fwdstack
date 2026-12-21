package main

import (
	"errors"
	"fmt"
	"strings"

	"github.com/medivhc/fwdstack/internal/config"
	"github.com/medivhc/fwdstack/internal/portmap"
	"github.com/medivhc/fwdstack/internal/queue"
	"github.com/medivhc/fwdstack/internal/queue/fifo"
	"github.com/medivhc/fwdstack/internal/queue/shaper"
)

// preflightConfig performs the runtime-shape checks that config.Validate
// intentionally leaves to embedding callers or to the factories: it builds no
// queues for I/O, opens no devices and mutates nothing. It is used by
// -check-config so a successful preflight predicts that this CLI build can
// actually assemble the configured queues and port mappings.
func preflightConfig(cfg config.Config) error {
	var problems []string
	addProblem := func(format string, args ...any) {
		problems = append(problems, fmt.Sprintf(format, args...))
	}

	specs, err := portMapSpecsFromConfig(cfg)
	if err != nil {
		addProblem("%v", err)
	} else {
		for i, spec := range specs {
			if spec.Enabled && spec.Direction == portmap.RemoteForward {
				addProblem("port_map[%d] (%s): enabled direction R requires a nexus RemoteTransport, which is not available in this build", i, spec.ID)
			}
		}
	}

	registry := queue.NewRegistry()
	for _, register := range []func(queue.Registry) error{
		fifo.Register,
		shaper.Register,
		shaper.RegisterFair,
		shaper.RegisterPrio,
	} {
		if err := register(registry); err != nil {
			addProblem("register queue factory: %v", err)
		}
	}
	// queues[] entries are authoritative; ifaces[].queue is only the fallback
	// for an interface without an explicit queues[] entry, matching the daemon.
	queuedIfaces := make(map[int]bool, len(cfg.Queues))
	for i, qc := range cfg.Queues {
		queuedIfaces[qc.Iface] = true
		limit := qc.Limit
		if limit == 0 {
			limit = queue.DefaultLimit
		}
		q, qerr := registry.New(queue.Config{Kind: qc.Kind, Limit: limit, Raw: qc.Raw})
		if qerr != nil {
			addProblem("queues[%d] for interface %d: %v", i, qc.Iface, qerr)
			continue
		}
		_ = q.Close()
	}
	for i, iface := range cfg.Ifaces {
		if queuedIfaces[i] {
			continue
		}
		kind := strings.TrimSpace(iface.Queue)
		if kind == "" {
			continue
		}
		q, qerr := registry.New(queue.Config{Kind: kind, Limit: queue.DefaultLimit})
		if qerr != nil {
			addProblem("ifaces[%d] (%s).queue: %v", i, iface.Name, qerr)
			continue
		}
		_ = q.Close()
	}

	if len(problems) > 0 {
		return errors.New("runtime preflight failed:\n  - " + strings.Join(problems, "\n  - "))
	}
	return nil
}
