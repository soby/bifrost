package handlers

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime/multipart"
	"strings"

	"github.com/maximhq/bifrost/core/schemas"
	"github.com/maximhq/bifrost/framework/plugins"
	"github.com/maximhq/bifrost/transports/v2/bifrost-http/lib"
	"github.com/valyala/fasthttp"
)

// HasPreBodyHook selects request streaming when the server starts. Keep the
// existing buffered server for installations without a pre-body hook.
func HasPreBodyHook(config *lib.Config) bool {
	if config != nil {
		for _, p := range config.GetLoadedHTTPTransportPlugins() {
			if plugins.AsHTTPTransportPreBodyPlugin(p) != nil {
				return true
			}
		}
	}
	return false
}

var errBodyBudgetWait = errors.New("request ended while waiting for body memory")

type admissionKey struct{}

// fasthttp closes request user values after writing the response, including a
// streamed response, and before returning body buffers to their shared pools.
type bodyAdmission struct {
	request *fasthttp.RequestCtx
	hooks   *schemas.BifrostContext
	cancel  context.CancelFunc
}

func admission(ctx *fasthttp.RequestCtx) *bodyAdmission {
	a, _ := ctx.UserValue(admissionKey{}).(*bodyAdmission)
	return a
}

// Keep snapshots for mixed chains, including plugins loaded since admission.
func borrowBodies(ctx *fasthttp.RequestCtx, chain []schemas.HTTPTransportPlugin) bool {
	if admission(ctx) == nil {
		return false
	}
	for _, p := range chain {
		if plugins.AsHTTPTransportPreBodyPlugin(p) == nil {
			return false
		}
	}
	return true
}

func (a *bodyAdmission) budget() schemas.HTTPBodyBudget {
	if a == nil {
		return nil
	}
	b, _ := a.hooks.TrustedValue(schemas.BifrostContextKeyHTTPBodyBudget).(schemas.HTTPBodyBudget)
	return b
}

func (a *bodyAdmission) Close() error {
	a.hooks.Cancel()
	a.cancel()
	a.request.Request.ReleaseBody(0)
	a.request.Request.RemoveMultipartFormFiles()
	a.request.Response.ReleaseBody(0)
	if b := a.budget(); b != nil {
		return b.Close()
	}
	return nil
}

func admitRequestBody(config *lib.Config, next fasthttp.RequestHandler) fasthttp.RequestHandler {
	maxBytes := requestBodyCap(config)
	fail := lib.RequestErrorHandler(maxBytes/(1024*1024), logger.Warn)
	return func(ctx *fasthttp.RequestCtx) {
		watched, cancel := lib.ClientDisconnectContext(ctx)
		a := &bodyAdmission{request: ctx, hooks: schemas.NewBifrostContext(watched, schemas.NoDeadline), cancel: cancel}
		ctx.SetUserValue(admissionKey{}, a)
		if !a.runHooks(config) {
			return
		}
		req := &ctx.Request
		if req.IsBodyStream() {
			n := req.Header.ContentLength()
			body, err := a.read(req.BodyStream(), n, maxBytes)
			if errors.Is(err, errBodyBudgetWait) {
				SendError(ctx, fasthttp.StatusServiceUnavailable, errBodyBudgetWait.Error())
				return
			}
			if err != nil {
				fail(ctx, err)
				return
			}
			if err := req.CloseBodyStream(); err != nil {
				fail(ctx, err)
				return
			}
			req.SetBodyRaw(body)
			if n < 0 {
				req.Header.SetContentLength(len(body))
			}
		}
		next(ctx)
	}
}

func (a *bodyAdmission) runHooks(config *lib.Config) bool {
	ctx := a.request
	req := lib.BuildHTTPRequestFromFastHTTP(ctx)
	defer schemas.ReleaseHTTPRequest(req)
	defer func() { appendTransportPluginLogs(ctx, a.hooks.DrainPluginLogs()) }()
	for _, p := range config.GetLoadedHTTPTransportPlugins() {
		hook := plugins.AsHTTPTransportPreBodyPlugin(p)
		if hook == nil {
			continue
		}
		name := p.GetName()
		scope := a.hooks.WithPluginScope(&name)
		resp, err := hook.HTTPTransportPreBodyHook(scope, req)
		scope.ReleasePluginScope()
		if err != nil {
			SendError(ctx, fasthttp.StatusInternalServerError, lib.ClientSafeInternalErrorMessage)
			return false
		}
		if resp != nil {
			applyHTTPResponseToCtx(ctx, resp, false)
			return false
		}
	}
	// A metadata hook must not replace the stream or change its framing.
	req.Body = nil
	for key := range req.Headers {
		if strings.EqualFold(key, fasthttp.HeaderContentLength) || strings.EqualFold(key, fasthttp.HeaderTransferEncoding) {
			delete(req.Headers, key)
		}
	}
	return applyHTTPRequestToCtx(ctx, req)
}

func (a *bodyAdmission) read(src io.Reader, n, limit int) ([]byte, error) {
	if n > limit {
		return nil, fasthttp.ErrBodyTooLarge
	}
	budget := a.budget()
	if n >= 0 {
		if budget != nil && n > 0 {
			if err := budget.Grow(a.hooks, int64(n)); err != nil {
				return nil, errors.Join(errBodyBudgetWait, err)
			}
		}
		body := make([]byte, n)
		_, err := io.ReadFull(src, body)
		return body, err
	}
	dst := bodyWriter{ctx: a.hooks, budget: budget, limit: limit}
	_, err := io.Copy(&dst, src)
	return dst.body, err
}

// Unknown lengths, including decoded content, are charged as data arrives.
type bodyWriter struct {
	ctx    context.Context
	budget schemas.HTTPBodyBudget
	limit  int
	body   []byte
}

func (w *bodyWriter) Write(p []byte) (int, error) {
	if len(p) > w.limit-len(w.body) {
		return 0, fasthttp.ErrBodyTooLarge
	}
	// Reserve the missing bytes before append. Its allocator may round up,
	// so account for that spare capacity once and reuse it on later writes.
	missing := len(w.body) + len(p) - cap(w.body)
	if w.budget != nil && missing > 0 {
		if err := w.budget.Grow(w.ctx, int64(missing)); err != nil {
			return 0, errors.Join(errBodyBudgetWait, err)
		}
	}
	w.body = append(w.body, p...)
	if w.budget != nil && missing > 0 && cap(w.body) > len(w.body) {
		if err := w.budget.Grow(w.ctx, int64(cap(w.body)-len(w.body))); err != nil {
			return 0, errors.Join(errBodyBudgetWait, err)
		}
	}
	return len(p), nil
}

// Parse the admitted bytes as a stream so large files spill to disk. Keep the
// same bytes alongside the form. Re-encoding the form loses headers and order.
func parseAdmittedForm(config *lib.Config, next fasthttp.RequestHandler) fasthttp.RequestHandler {
	maxBytes := requestBodyCap(config)
	fail := lib.RequestErrorHandler(maxBytes/(1024*1024), logger.Warn)
	return func(ctx *fasthttp.RequestCtx) {
		req := &ctx.Request
		if len(req.Header.MultipartFormBoundary()) != 0 && len(req.Body()) > 0 {
			body := req.Body()
			req.SetBodyStream(bytes.NewReader(body), len(body))
			_, err := req.MultipartFormWithLimit(maxBytes)
			closeErr := req.CloseBodyStream()
			if closeErr == nil {
				req.SwapBody(body)
				if errors.Is(err, multipart.ErrMessageTooLarge) {
					// The stream parser also limits text fields by its small
					// file-spill allowance. Use the buffered parser on the
					// already admitted bytes for forms that exceed it.
					req.RemoveMultipartFormFiles()
					// The buffered parser retains the files and values
					// alongside the original bytes until request reset.
					a := admission(ctx)
					if b := a.budget(); b != nil {
						if err := b.Grow(a.hooks, int64(len(body))); err != nil {
							SendError(ctx, fasthttp.StatusServiceUnavailable, errBodyBudgetWait.Error())
							return
						}
					}
					_, err = req.MultipartFormWithLimit(maxBytes)
				}
			}
			if err != nil || closeErr != nil {
				fail(ctx, errors.Join(err, closeErr))
				return
			}
		}
		next(ctx)
	}
}
