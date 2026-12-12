//go:build !cgo

package platform

// CGOEnabled reports how this binary was built so -platform-info can prove the
// cross-platform artifacts are cgo-free.
const CGOEnabled = false
