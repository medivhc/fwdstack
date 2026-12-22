package porttarget

import (
	"strings"
	"testing"
)

func TestParseTCPTargets(t *testing.T) {
	for _, tc := range []struct {
		raw, address string
	}{
		{"10.0.0.2:80", "10.0.0.2:80"},
		{"  example.com:443  ", "example.com:443"},
		{"[2001:db8::1]:8080", "[2001:db8::1]:8080"},
	} {
		got, err := Parse(tc.raw)
		if err != nil {
			t.Fatalf("Parse(%q): %v", tc.raw, err)
		}
		if got.Network != NetworkTCP || got.Address != tc.address || got.Raw != strings.TrimSpace(tc.raw) {
			t.Fatalf("Parse(%q) = %+v", tc.raw, got)
		}
	}
}

func TestParseUnixTargets(t *testing.T) {
	for _, raw := range []string{"unix:/tmp/fwdstack.sock", "UNIX:/run/fwdstack/app.sock"} {
		got, err := Parse(raw)
		if err != nil {
			t.Fatalf("Parse(%q): %v", raw, err)
		}
		path := strings.TrimSpace(raw)[len("unix:"):]
		if got.Network != NetworkUnix || got.Address != path || got.Raw != strings.TrimSpace(raw) {
			t.Fatalf("Parse(%q) = %+v", raw, got)
		}
	}
}

func TestParseRejectsInvalidTargets(t *testing.T) {
	long := "unix:/" + strings.Repeat("a", MaxUnixPathBytes)
	for _, tc := range []struct {
		raw  string
		want string
	}{
		{"", "must not be empty"},
		{"   ", "must not be empty"},
		{"10.0.0.2", "invalid host:port"},
		{":80", "host must not be empty"},
		{"bad host:80", "whitespace"},
		{"10.0.0.2:0", "1..65535"},
		{"10.0.0.2:65536", "1..65535"},
		{"10.0.0.2:abc", "1..65535"},
		{"unix:", "must not be empty"},
		{"unix:relative.sock", "must be absolute"},
		{"unix:/tmp/bad\x00sock", "NUL"},
		{"unix:/tmp/bad\nsock", "control"},
		{long, "max 107"},
	} {
		if _, err := Parse(tc.raw); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("Parse(%q) err = %v, want substring %q", tc.raw, err, tc.want)
		}
	}
}
