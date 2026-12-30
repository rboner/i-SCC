package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"
)

// stopGrace is how long a server waits for open requests when it is told to
// stop. A test makes it shorter.
var stopGrace = 5 * time.Second

// serve answers requests on addr until the context ends. It says where it
// listens, as "<name>: listening on <address>", so that a test that asked
// for any free port can find it.
func serve(ctx context.Context, out io.Writer, name, addr string, handler http.Handler) error {
	var listen net.ListenConfig
	listener, err := listen.Listen(ctx, "tcp", addr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", addr, err)
	}
	if _, err := fmt.Fprintf(out, "%s: listening on %s\n", name, listener.Addr()); err != nil {
		return err
	}

	web := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		<-ctx.Done()
		// Requests that are being answered get a moment to finish. What is
		// still open after it is cut off: an answer that takes longer, or a
		// connection on which no request has come yet, which the server
		// would otherwise wait for. Being asked to stop is not a failure.
		stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), stopGrace)
		defer cancel()
		if err := web.Shutdown(stopCtx); err != nil {
			_ = web.Close()
		}
	}()
	if err := web.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("serve: %w", err)
	}
	<-stopped
	return nil
}
