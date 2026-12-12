// Package contracts contains cross-package contract tests for fwdstack's data
// path. The package owns no production code: each test feeds one package's
// observable output into the next package and pins the input, output and error
// semantics at that boundary.
package contracts
