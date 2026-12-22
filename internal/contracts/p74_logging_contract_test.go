package contracts_test

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/medivhc/fwdstack/internal/config"
	"github.com/medivhc/fwdstack/internal/logging"
)

// TestContractConfigLogLevelDrivesLoggerThreshold fixes the config -> logging
// boundary: every normalized log_level accepted by config.Parse maps to the
// documented logger threshold, including the "warning" alias, and the emitted
// line format is stable and single-line.
func TestContractConfigLogLevelDrivesLoggerThreshold(t *testing.T) {
	cases := []struct {
		raw         string
		normalized  string
		debug, info bool
		warn, error bool
	}{
		{"debug", "debug", true, true, true, true},
		{"INFO", "info", false, true, true, true},
		{"warning", "warn", false, false, true, true},
		{"error", "error", false, false, false, true},
	}
	for _, tc := range cases {
		t.Run(tc.raw, func(t *testing.T) {
			cfg, err := config.Parse([]byte(fmt.Sprintf("log_level: %s\n", tc.raw)))
			if err != nil {
				t.Fatalf("config.Parse: %v", err)
			}
			if cfg.LogLevel != tc.normalized {
				t.Fatalf("LogLevel = %q, want %q", cfg.LogLevel, tc.normalized)
			}
			var buf bytes.Buffer
			logger := logging.New(&buf, logging.ParseLevel(cfg.LogLevel))
			if logger.Enabled(logging.LevelDebug) != tc.debug ||
				logger.Enabled(logging.LevelInfo) != tc.info ||
				logger.Enabled(logging.LevelWarn) != tc.warn ||
				logger.Enabled(logging.LevelError) != tc.error {
				t.Fatalf("threshold mismatch for %q: debug=%v info=%v warn=%v error=%v",
					cfg.LogLevel, logger.Enabled(logging.LevelDebug), logger.Enabled(logging.LevelInfo),
					logger.Enabled(logging.LevelWarn), logger.Enabled(logging.LevelError))
			}
			logger.Debugf("d")
			logger.Infof("i")
			logger.Warnf("w\ncontinued")
			logger.Errorf("e")
			for _, line := range strings.Split(strings.TrimSuffix(buf.String(), "\n"), "\n") {
				if line == "" {
					continue
				}
				if !strings.HasPrefix(line, "fwdstack: ") {
					t.Fatalf("line %q lacks fwdstack prefix", line)
				}
			}
			if tc.warn && !strings.Contains(buf.String(), `fwdstack: warn: w\ncontinued`+"\n") {
				t.Fatalf("warn output = %q, want escaped single line", buf.String())
			}
		})
	}

	if _, err := config.Parse([]byte("log_level: verbose\n")); err == nil {
		t.Fatal("config.Parse accepted unsupported log_level")
	}
}
