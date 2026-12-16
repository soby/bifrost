package utils

import (
	"context"
	"io"

	"github.com/maximhq/bifrost/core/schemas"
)

func responseBudget(ctx context.Context) schemas.HTTPResponseBudget {
	bc, ok := schemas.BifrostContextFromContext(ctx)
	if !ok || bc == nil {
		return nil
	}
	budget, _ := bc.TrustedValue(schemas.BifrostContextKeyHTTPBodyBudget).(schemas.HTTPResponseBudget)
	return budget
}

// DiscardResponse releases a failed attempt before backoff or fallback.
// A successful buffered response stays charged through transport delivery.
func DiscardResponse(ctx context.Context) {
	if budget := responseBudget(ctx); budget != nil {
		budget.SetResponseBytes(0, nil)
	}
}

// responseReader accounts for a buffer being filled without a known size.
// held can start with the encoded bytes still needed by a decompressor.
type responseReader struct {
	io.Reader
	budget schemas.HTTPResponseBudget
	held   int64
}

func (r *responseReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if n > 0 {
		r.held += int64(n)
		r.budget.SetResponseBytes(r.held, nil)
	}
	return n, err
}

func readResponseBytes(reader io.Reader, budget schemas.HTTPResponseBudget, held int64) ([]byte, error) {
	if budget == nil {
		return io.ReadAll(reader)
	}
	b, err := io.ReadAll(&responseReader{reader, budget, held})
	if err != nil {
		budget.SetResponseBytes(0, nil)
	}
	return b, err
}

// While the parser is assembling an event, charge what it reads. Once
// parsed, only that event counts, including its decode cost. Advancing
// releases it even if the next event is already in the scanner.
func (r *responseReader) event(data []byte) {
	r.held = 0
	r.budget.SetResponseBytes(int64(len(data)), data)
}

type budgetedSSEData struct {
	SSEDataReader
	input *responseReader
}

func (r *budgetedSSEData) ReadDataLine() ([]byte, error) {
	r.input.event(nil)
	data, err := r.SSEDataReader.ReadDataLine()
	r.input.event(data)
	return data, err
}

// Preserve both optional termination signals, including factory defaults.
func (r *budgetedSSEData) SawDoneMarker() bool      { return SSEStreamEndedOnMarker(r.SSEDataReader) }
func (r *budgetedSSEData) EndOnCommentAfterFinish() { SSEEndOnCommentAfterFinish(r.SSEDataReader) }
func (r *budgetedSSEData) EndedOnComment() bool     { return SSEEndedOnComment(r.SSEDataReader) }

type budgetedSSEEvent struct {
	SSEEventReader
	input *responseReader
}

func (r *budgetedSSEEvent) ReadEvent() (string, []byte, error) {
	r.input.event(nil)
	name, data, err := r.SSEEventReader.ReadEvent()
	r.input.event(data)
	return name, data, err
}
