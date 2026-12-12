//go:build linux && !android

package platform

const (
	tunBackendName = "Linux TUN (/dev/net/tun)"
)

func tunBackend() string    { return tunBackendName }
func supportsVnetHdr() bool { return true }
func privilegeHint() string { return "creating/configuring TUN requires root or CAP_NET_ADMIN" }
