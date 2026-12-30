// Command m9m-migrate bundles the migration CLI without cloud SDKs.
package main

import (
	"os"

	"github.com/neul-labs/m9m/internal/migration"
)

func main() {
	if migration.Command().Execute() != nil {
		os.Exit(1)
	}
}
