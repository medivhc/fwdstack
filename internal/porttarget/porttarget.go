// Package porttarget parses port_map[].target values shared by configuration
// validation, CLI preflight and the portmap dialer.
package porttarget

import (
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"unicode"
)

// Supported dial networks. TCP targets use host:port; Unix targets use
// unix:/absolute/path.
const (
	NetworkTCP  = "tcp"
	NetworkUnix = "unix"
)

// MaxUnixPathBytes is the largest filesystem socket path accepted in a unix:
// target. Linux sockaddr_un.sun_path is 108 bytes including the trailing NUL.
const MaxUnixPathBytes = 107

// Target is a parsed port_map target ready for net.Dialer.DialContext.
type Target struct {
	// Raw is the trimmed original target as configured.
	Raw string
	// Network is "tcp" or "unix".
	Network string
	// Address is host:port for TCP or the filesystem path for Unix.
	Address string
}

// Parse validates a port_map target and returns its dial network/address.
// It accepts host:port and unix:/absolute/path (prefix case-insensitive).
// NUL bytes and control characters are rejected in every form.
func Parse(raw string) (Target, error) {
	target := strings.TrimSpace(raw)
	if target == "" {
		return Target{}, errors.New("must not be empty")
	}
	if len(target) >= len("unix:") && strings.EqualFold(target[:len("unix:")], "unix:") {
		path := target[len("unix:"):]
		if path == "" {
			return Target{}, errors.New("unix socket path must not be empty")
		}
		if strings.ContainsRune(path, '\x00') {
			return Target{}, errors.New("unix socket path must not contain NUL")
		}
		if strings.IndexFunc(path, unicode.IsControl) >= 0 {
			return Target{}, errors.New("unix socket path must not contain control characters")
		}
		if !strings.HasPrefix(path, "/") {
			return Target{}, fmt.Errorf("unix socket path %q must be absolute (start with /)", path)
		}
		if len(path) > MaxUnixPathBytes {
			return Target{}, fmt.Errorf("unix socket path is %d bytes (max %d)", len(path), MaxUnixPathBytes)
		}
		return Target{Raw: target, Network: NetworkUnix, Address: path}, nil
	}

	host, portStr, err := net.SplitHostPort(target)
	if err != nil {
		return Target{}, fmt.Errorf("invalid host:port: %v", err)
	}
	if host == "" {
		return Target{}, errors.New("host must not be empty")
	}
	if strings.IndexFunc(host, unicode.IsSpace) >= 0 {
		return Target{}, fmt.Errorf("host %q contains whitespace", host)
	}
	if strings.IndexFunc(host, unicode.IsControl) >= 0 {
		return Target{}, fmt.Errorf("host %q contains control characters", host)
	}
	if len(host) > 253 {
		return Target{}, errors.New("host is longer than 253 bytes")
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return Target{}, fmt.Errorf("port %q must be 1..65535", portStr)
	}
	return Target{Raw: target, Network: NetworkTCP, Address: target}, nil
}
