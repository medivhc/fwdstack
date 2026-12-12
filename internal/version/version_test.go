package version

import (
	"strings"
	"testing"
)

func TestFullIncludesBuildIdentity(t *testing.T) {
	got := Full()
	for _, want := range []string{Version, "commit", Commit, "built", Date} {
		if !strings.Contains(got, want) {
			t.Fatalf("Full() = %q, missing %q", got, want)
		}
	}
}
