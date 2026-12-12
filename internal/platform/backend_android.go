//go:build android

package platform

const (
	tunBackendName = "Android VpnService fd"
)

func tunBackend() string    { return tunBackendName }
func supportsVnetHdr() bool { return false }
func privilegeHint() string {
	return "VpnService consent is granted by the system; root is not required"
}
