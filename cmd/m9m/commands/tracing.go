package commands

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/neul-labs/m9m/internal/monitoring"
)

// Keep exporter errors off stdout, which may carry machine-readable results.
func startTracing() func() {
	manager, err := monitoring.TracingFromEnv()
	if err != nil {
		fmt.Fprintln(os.Stderr, "Could not initialize tracing:", err)
	}
	if manager == nil {
		return func() {}
	}
	return func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := manager.Shutdown(ctx); err != nil {
			fmt.Fprintln(os.Stderr, "Could not flush tracing:", err)
		}
	}
}
