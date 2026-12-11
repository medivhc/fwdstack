// Command fwdstack runs the user-space L3/L4 forwarding stack.
package main

import (
	"fmt"
	"os"

	"github.com/medivhc/fwdstack/internal/errs"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "fwdstack:", err)
		os.Exit(1)
	}
}

func run() error {
	return errs.ErrNotImplemented
}
