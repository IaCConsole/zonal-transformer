// Command zonal-transformer statically transforms rendered Kubernetes
// manifests into a zonal, availability-aware layout.
package main

import (
	"os"

	"github.com/IaCConsole/zonal-transformer/internal/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
