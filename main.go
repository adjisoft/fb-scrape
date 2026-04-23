package main

import (
	"os"

	"fb-scrape/internal/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:]))
}
