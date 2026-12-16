package lib

import (
	"context"
	"crypto/tls"
	"net"
	"syscall"
	"time"

	"github.com/valyala/fasthttp"
)

// DefaultClientDisconnectPollInterval is how often an in-flight request's
// client socket is peeked for a close while the handler is still waiting on
// core (header wait on the upstream, retry backoff). Requests that finish
// sooner than this never pay for a peek.
const DefaultClientDisconnectPollInterval = 500 * time.Millisecond

// peekResult is what one non-consuming look at the client socket found.
type peekResult int

const (
	peekAlive        peekResult = iota // nothing to read, socket open
	peekClosed                         // peer sent FIN or RST: the client is gone
	peekUndetermined                   // bytes pending (a pipelined request) or an unsupported socket
)

// startClientDisconnectWatcher cancels the request context when the client
// closes its socket before Bifrost has written anything back.
//
// fasthttp's RequestCtx.Done fires only on server shutdown and the reactive
// cancel in the streaming handlers fires only when an SSE write fails, so a
// client that leaves while core is still waiting on a silent upstream or
// sleeping between retries was invisible (issue #7035). The watcher peeks at
// the socket with MSG_PEEK, which consumes nothing, so it cannot interfere
// with fasthttp's own reads once the handler returns. With a TLS edge a
// graceful close sends close_notify bytes first, which reads as pending data;
// only resets are then detected. Behind a reverse proxy detection depends on
// the proxy closing its upstream connection on client abort.
//
// It is a no-op for sockets that cannot be peeked (fasthttputil.PipeConns,
// net.Pipe, non-unix platforms) and stops as soon as the context ends.
func startClientDisconnectWatcher(conn net.Conn, ctx context.Context, cancel context.CancelFunc) {
	raw := rawConnOf(conn)
	if raw == nil {
		return
	}
	go func() {
		ticker := time.NewTicker(DefaultClientDisconnectPollInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			switch peekClientSocket(raw) {
			case peekAlive:
			case peekClosed:
				cancel()
				return
			default:
				return
			}
		}
	}()
}

// ClientDisconnectContext returns a context for work done on behalf of ctx's request before
// the request has a BifrostContext: it ends when the client closes its socket (see
// startClientDisconnectWatcher for what is detected), when the server shuts down, or when
// cancel is called. The caller must call cancel when the work is done.
// The returned context carries cancellation only. Value does not delegate
// to the pooled RequestCtx, which can be reused as soon as the handler exits.
func ClientDisconnectContext(ctx *fasthttp.RequestCtx) (context.Context, context.CancelFunc) {
	// Capture Done synchronously. WithCancel(ctx) can read it again from
	// a goroutine after server shutdown has cleared the channel.
	var shutdown <-chan struct{}
	func() {
		// A zero-value RequestCtx has no server.
		defer func() { _ = recover() }()
		shutdown = ctx.Done()
	}()
	watched, cancel := context.WithCancel(context.Background())
	if shutdown != nil {
		select {
		case <-shutdown:
			cancel()
			return watched, cancel
		default:
			go forwardShutdown(shutdown, watched, cancel)
		}
	}
	startClientDisconnectWatcher(ctx.Conn(), watched, cancel)
	return watched, cancel
}

func forwardShutdown(shutdown <-chan struct{}, watched context.Context, cancel context.CancelFunc) {
	select {
	case <-shutdown:
		cancel()
	case <-watched.Done():
	}
}

// rawConnOf unwraps TLS and returns the socket's raw handle, or nil when the
// connection cannot be peeked.
func rawConnOf(conn net.Conn) syscall.RawConn {
	if conn == nil {
		return nil
	}
	if tlsConn, ok := conn.(*tls.Conn); ok {
		conn = tlsConn.NetConn()
	}
	sc, ok := conn.(syscall.Conn)
	if !ok {
		return nil
	}
	raw, err := sc.SyscallConn()
	if err != nil {
		return nil
	}
	return raw
}
