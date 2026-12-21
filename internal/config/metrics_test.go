package config

import (
	"bytes"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestMetricsDefaultsAndParse(t *testing.T) {
	def := Default()
	if def.Metrics.Enabled {
		t.Fatal("metrics.enabled default = true, want false")
	}
	if def.Metrics.Listen != DefaultMetricsListen {
		t.Fatalf("metrics.listen default = %q, want %q", def.Metrics.Listen, DefaultMetricsListen)
	}
	if err := def.Validate(); err != nil {
		t.Fatalf("Default().Validate(): %v", err)
	}

	cfg, err := Parse([]byte("metrics:\n  enabled: true\n"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if !cfg.Metrics.Enabled || cfg.Metrics.Listen != DefaultMetricsListen {
		t.Fatalf("metrics = %+v, want enabled with default listen", cfg.Metrics)
	}

	cfg, err = Parse([]byte("metrics:\n  enabled: true\n  listen: \" 127.0.0.1:9200 \"\n"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if !cfg.Metrics.Enabled || cfg.Metrics.Listen != "127.0.0.1:9200" {
		t.Fatalf("metrics = %+v, want trimmed listen", cfg.Metrics)
	}

	// Write -> Parse must reach the same value.
	var buf bytes.Buffer
	if err := Write(&buf, cfg); err != nil {
		t.Fatalf("Write: %v", err)
	}
	again, err := Parse(buf.Bytes())
	if err != nil {
		t.Fatalf("Parse(Write()): %v", err)
	}
	if !reflect.DeepEqual(cfg, again) {
		t.Fatalf("round trip differs:\nfirst:  %+v\nsecond: %+v", cfg.Metrics, again.Metrics)
	}
}

func TestMetricsValidation(t *testing.T) {
	tests := []struct {
		name string
		doc  string
		want string
	}{
		{"missing port", "metrics:\n  listen: 127.0.0.1\n", "metrics.listen"},
		{"bad port", "metrics:\n  listen: 127.0.0.1:http\n", "invalid port"},
		{"zero port", "metrics:\n  listen: 127.0.0.1:0\n", "invalid port"},
		{"port too large", "metrics:\n  listen: 127.0.0.1:70000\n", "invalid port"},
		{"host whitespace", "metrics:\n  listen: \"127.0.0.1 :9100\"\n", "whitespace"},
		{"nul byte", "metrics:\n  listen: \"127.0.0.1:9100\\u0000\"\n", "NUL"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse([]byte(tt.doc))
			if err == nil {
				t.Fatalf("Parse accepted invalid document:\n%s", tt.doc)
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error %q does not contain %q", err, tt.want)
			}
			var ve *ValidationError
			if !errors.As(err, &ve) {
				t.Fatalf("error type = %T, want *ValidationError", err)
			}
		})
	}
}
