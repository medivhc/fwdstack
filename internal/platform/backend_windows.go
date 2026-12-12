//go:build windows

package platform

const (
	tunBackendName = "Wintun (wintun.dll)"
)

func tunBackend() string    { return tunBackendName }
func supportsVnetHdr() bool { return false }
func privilegeHint() string { return "creating a Wintun adapter may require Administrator privileges" }
