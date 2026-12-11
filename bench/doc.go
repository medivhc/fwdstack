// Package bench hosts cross-package performance benchmarks for fwdstack.
//
// All benchmarks live in *_test.go files, so the package has no runtime
// footprint. doc.go keeps `go build ./...` and `go vet ./...` working for the
// directory.
package bench
