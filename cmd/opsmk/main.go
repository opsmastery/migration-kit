// Command opsmk is the Observability Migration Kit CLI.
package main

import (
	"os"

	"github.com/opsmastery/migration-kit/internal/cli"
)

func main() {
	os.Exit(cli.Execute())
}
