//go:build !windows

package wintun

// Adapter is the non-Windows stub. It exists so the rest of the tree can be
// built and tested on Linux, macOS and Android without cgo or a Wintun DLL.
type Adapter struct{}

// Open always returns ErrUnsupported away from Windows.
func Open(Config) (*Adapter, error) { return nil, ErrUnsupported }

// ReadPacket always returns ErrUnsupported away from Windows.
func (*Adapter) ReadPacket([]byte) (int, error) { return 0, ErrUnsupported }

// WritePacket always returns ErrUnsupported away from Windows.
func (*Adapter) WritePacket([]byte) error { return ErrUnsupported }

// MTU always returns ErrUnsupported away from Windows.
func (*Adapter) MTU() (int, error) { return 0, ErrUnsupported }

// Name always returns ErrUnsupported away from Windows.
func (*Adapter) Name() (string, error) { return "", ErrUnsupported }

// Close is a no-op away from Windows.
func (*Adapter) Close() error { return nil }
