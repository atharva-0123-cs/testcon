package main

import (
	"os"

	"github.com/atharva/pika/internal/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:]))
}
