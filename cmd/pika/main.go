package main

import (
	"os"

	"github.com/containers/storage/pkg/reexec"

	"github.com/atharva/pika/core/cli"
)

func main() {
	if reexec.Init() {
		return
	}
	os.Exit(cli.Run(os.Args[1:]))
}
