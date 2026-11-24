package main

import (
	"os"

	"github.com/xity4uu-a11y/billzero/internal/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:], os.Stdout, os.Stderr))
}
