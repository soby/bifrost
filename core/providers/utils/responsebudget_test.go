package utils

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/maximhq/bifrost/core/schemas"
	"github.com/valyala/fasthttp"
)

type observedResponse struct {
	bytes, peak int64
	document    string
}

func (r *observedResponse) SetResponseBytes(n int64, doc []byte) {
	r.bytes = n
	r.peak = max(r.peak, n)
	r.document = string(doc)
}

func observeResponse(t *testing.T) (*schemas.BifrostContext, *observedResponse) {
	t.Helper()
	root := schemas.NewBifrostContext(t.Context(), schemas.NoDeadline)
	t.Cleanup(root.Cancel)
	budget := new(observedResponse)
	root.SetTrustedValue(schemas.BifrostContextKeyHTTPBodyBudget, budget)
	child := schemas.NewBifrostContext(root, schemas.NoDeadline)
	t.Cleanup(child.Cancel)
	return child, budget
}

func TestResponseBudgetOnAttempt(t *testing.T) {
	const doc = "{\"nested\":[{}]}"
	var encoded bytes.Buffer
	zw := gzip.NewWriter(&encoded)
	if _, err := io.WriteString(zw, doc); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	client := newAttemptTimeoutServer(t, func(ctx *fasthttp.RequestCtx) {
		calls.Add(1)
		ctx.Response.Header.Set("Content-Encoding", "gzip")
		ctx.SetBody(encoded.Bytes())
	}, false)
	ctx, budget := observeResponse(t)
	var wrapped context.Context = ctx
	if deadline, ok := t.Deadline(); ok {
		child, cancel := context.WithDeadline(ctx, deadline)
		defer cancel()
		wrapped = child
	}
	var req fasthttp.Request
	var resp fasthttp.Response
	req.SetRequestURI("http://upstream/")
	_, failure, wait := MakeRequestWithContext(wrapped, client, &req, &resp)
	defer wait()
	if failure != nil || budget.bytes != int64(encoded.Len()) {
		t.Fatalf("wire bytes %d, error %v", budget.bytes, failure)
	}
	body, large, failure := FinalizeResponseWithLargeDetection(ctx, &resp, nil)
	if failure != nil || large || string(body) != doc || calls.Load() != 1 {
		t.Fatalf("body=%s large=%t calls=%d failure=%v", body, large, calls.Load(), failure)
	}
	if budget.peak != int64(encoded.Len()+len(doc)) || budget.bytes != int64(len(doc)) || budget.document != doc {
		t.Fatalf("decoded %+v", budget)
	}
}

func TestResponseBodyAccounting(t *testing.T) {
	for _, tc := range []struct {
		name, wire string
		limit      int
		want       string
		fail       bool
	}{
		{"known", "200 OK\r\nContent-Length: 3\r\n\r\nabc", 0, "abc", false},
		{"identity", "200 OK\r\nConnection: close\r\n\r\nabc", 0, "abc", false},
		{"no body", "204 No Content\r\n\r\n", 0, "", false},
		{"short", "200 OK\r\nContent-Length: 3\r\n\r\na", 0, "", true},
		{"trailer", "200 OK\r\nTransfer-Encoding: chunked\r\nTrailer: X-Done\r\n\r\n3\r\nabc\r\n0\r\nX-Done: yes\r\n\r\n", 0, "abc", false},
		{"short trailer", "200 OK\r\nTransfer-Encoding: chunked\r\nTrailer: X-Done\r\n\r\n3\r\nabc\r\n0\r\nX-Done: y", 0, "", true},
		{"client maximum", "200 OK\r\nTransfer-Encoding: chunked\r\n\r\n3\r\nabc\r\n0\r\n\r\n", 2, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, budget := observeResponse(t)
			var resp fasthttp.Response
			br := bufio.NewReader(strings.NewReader("HTTP/1.1 " + tc.wire))
			if err := readResponseHeaders(&resp, br); err != nil {
				t.Fatal(err)
			}
			err := readBufferedBody(ctx, &resp, br, tc.limit)
			if (err != nil) != tc.fail || budget.bytes != int64(len(tc.want)) || (!tc.fail && string(resp.Body()) != tc.want) {
				t.Fatalf("error=%v response=%s held=%d", err, resp.Body(), budget.bytes)
			}
			if tc.name == "trailer" && string(resp.Header.Peek("X-Done")) != "yes" {
				t.Fatal("trailer lost")
			}
			if tc.name == "short" && budget.peak != 3 {
				t.Fatal("declared length not charged before reading")
			}
		})
	}
}

func TestResponseBudgetHTTPBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "body")
	}))
	defer srv.Close()
	for _, complete := range []bool{false, true} {
		ctx, budget := observeResponse(t)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := DoAttemptHTTPRequest(srv.Client(), req)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = io.ReadFull(resp.Body, make([]byte, 1)); err != nil || budget.bytes != 1 {
			t.Fatalf("partial read %d %v", budget.bytes, err)
		}
		var want int64
		if complete {
			if _, err = io.ReadAll(resp.Body); err != nil {
				t.Fatal(err)
			}
			want = 4
		}
		if err = resp.Body.Close(); err != nil || budget.bytes != want {
			t.Fatalf("after close %d, want %d, %v", budget.bytes, want, err)
		}
	}
}

func TestResponseBudgetSSE(t *testing.T) {
	ctx, budget := observeResponse(t)
	wire := "data: [{}]\n\ndata: 0\n\ndata: [DONE]\n\n"
	reader := GetSSEDataReader(ctx, strings.NewReader(wire))
	for _, want := range []string{"[{}]", "0"} {
		data, err := reader.ReadDataLine()
		if err != nil || string(data) != want || budget.document != want || budget.bytes != int64(len(want)) {
			t.Fatalf("data=%s budget=%+v err=%v", data, budget, err)
		}
	}
	if _, err := reader.ReadDataLine(); !errors.Is(err, io.EOF) || !SSEStreamEndedOnMarker(reader) || budget.bytes != 0 || budget.peak < int64(len(wire)) {
		t.Fatalf("end=%v budget=%+v", err, budget)
	}
	src := strings.NewReader("event: text\ndata: {}\n\n")
	idle, stop := NewIdleTimeoutReader(src, src, GetStreamIdleTimeout(ctx), ctx)
	defer stop()
	events := GetSSEEventReader(ctx, idle)
	name, data, err := events.ReadEvent()
	if err != nil || name != "text" || string(data) != "{}" || budget.document != "{}" {
		t.Fatalf("event %s %s %v budget=%+v", name, data, err, budget)
	}
	stop()
	if budget.bytes != 0 {
		t.Fatal("early close retained an event")
	}
}
