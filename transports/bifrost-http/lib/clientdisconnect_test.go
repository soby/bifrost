package lib

import (
	"context"
	"errors"
	"net"
	"testing"

	"github.com/valyala/fasthttp"
)

// ClientDisconnectContext ends when the client closes its socket while the handler is still
// working on the request.
func TestClientDisconnectContextEndsWhenTheClientLeaves(t *testing.T) {
	if !clientDisconnectPeekSupported {
		t.Skip("no socket peeking on this platform, so a client disconnect is not observed")
	}
	started := make(chan struct{})
	outcome := make(chan error, 1)
	client := serveOneConnection(t, func(ctx *fasthttp.RequestCtx) {
		watched, cancel := ClientDisconnectContext(ctx)
		defer cancel()
		close(started)
		<-watched.Done()
		outcome <- watched.Err()
	})
	if _, err := client.Write([]byte(chatCompletionRawRequest)); err != nil {
		t.Fatalf("write request: %v", err)
	}
	<-started
	client.Close()
	if err := <-outcome; !errors.Is(err, context.Canceled) {
		t.Fatalf("context error = %v, want context.Canceled once the client is gone", err)
	}
}

// Its cancel func ends it, and a RequestCtx with no server or connection behind it (as in
// handler unit tests) still yields a usable context.
func TestClientDisconnectContextCancel(t *testing.T) {
	watched, cancel := ClientDisconnectContext(&fasthttp.RequestCtx{})
	if err := watched.Err(); err != nil {
		t.Fatalf("a fresh context must be live, got %v", err)
	}
	cancel()
	<-watched.Done()
	if err := watched.Err(); !errors.Is(err, context.Canceled) {
		t.Fatalf("context error = %v, want context.Canceled", err)
	}
}

// Server shutdown must unblock a handler even while the client stays connected.
func TestClientDisconnectContextServerShutdown(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	ready := make(chan struct{})
	outcome := make(chan error, 1)
	srv := &fasthttp.Server{Handler: func(ctx *fasthttp.RequestCtx) {
		ctx.SetUserValue("private", "local")
		watched, cancel := ClientDisconnectContext(ctx)
		defer cancel()
		if watched.Value("private") != nil {
			t.Error("retained pooled request values")
		}
		close(ready)
		<-watched.Done()
		late, stop := ClientDisconnectContext(ctx)
		defer stop()
		if late.Err() != context.Canceled {
			t.Error("shutdown must cancel new waits immediately")
		}
		ctx.SetConnectionClose()
		outcome <- watched.Err()
	}}
	stopped := make(chan error, 1)
	go func() { stopped <- srv.Serve(ln) }()
	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if _, err = conn.Write([]byte(chatCompletionRawRequest)); err != nil {
		t.Fatal(err)
	}
	<-ready
	if err = srv.Shutdown(); err != nil {
		t.Fatal(err)
	}
	if err = <-stopped; err != nil {
		t.Fatal(err)
	}
	if err = <-outcome; err != context.Canceled {
		t.Errorf("shutdown returned %v", err)
	}
}

func TestShutdownForwarderExitsBeforeServerShutdown(t *testing.T) {
	shutdown := make(chan struct{})
	watched, cancel := context.WithCancel(context.Background())
	exited := make(chan struct{})
	go func() { defer close(exited); forwardShutdown(shutdown, watched, cancel) }()
	cancel()
	<-exited
	close(shutdown)
}
