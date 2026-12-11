// Package errs holds sentinel errors shared by fwdstack packages.
package errs

import "errors"

// ErrNotImplemented marks the W-02 skeleton stubs. Implementations replace
// these returns as the corresponding work package lands.
var ErrNotImplemented = errors.New("fwdstack: not implemented")
