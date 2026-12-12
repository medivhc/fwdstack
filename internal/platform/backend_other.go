//go:build !linux && !android && !windows

package platform

const (
	tunBackendName = "unsupported (build-only)"
)

func tunBackend() string    { return tunBackendName }
func supportsVnetHdr() bool { return false }
func privilegeHint() string { return "no TUN backend on this platform" }
