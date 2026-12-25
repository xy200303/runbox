// Command runbox manages a host runboxd installation, business space tokens,
// container images, self-upgrades and cluster membership across Linux, macOS and Windows.
package main

import (
	"fmt"
	"io"
	"os"

	"github.com/xy200303/runbox/internal/cli"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

var version = sandbox.Version

func main() {
	cli.SetVersion(version)
	stdin := io.Reader(os.Stdin)
	if ttyPath := os.Getenv("RUNBOX_INSTALL_TTY"); ttyPath != "" && ttyPath != "-" {
		if f, err := os.Open(ttyPath); err == nil {
			defer f.Close()
			stdin = f
		}
	}
	if err := cli.Run(os.Args[1:], stdin, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "runbox:", err)
		os.Exit(1)
	}
}
