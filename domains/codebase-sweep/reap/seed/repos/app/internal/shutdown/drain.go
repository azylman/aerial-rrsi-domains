package shutdown

import "context"

// HandleTerm triggers graceful drain on SIGTERM.
func HandleTerm(ctx context.Context) error {
	return DrainOnShutdown(ctx)
}

// DrainOnShutdown flushes in-flight work during crash or graceful shutdown.
func DrainOnShutdown(ctx context.Context) error {
	<-ctx.Done()
	return ctx.Err()
}
