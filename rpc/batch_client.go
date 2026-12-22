package rpc

import (
	"bytes"
	"context"
	"encoding/json"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

const (
	defaultBatchEndpoint      = "/_rpc/batch"
	defaultBatchWindow        = 5 * time.Millisecond
	defaultBatchClientMaxSize = 20
)

// Transport executes a single RPC procedure call.
type Transport interface {
	Call(ctx context.Context, procName string, kind ProcedureKind, codec Codec, in any, outPtr any) error
}

// BatchPoster is optionally implemented by a base Transport passed to
// NewBatchTransport to customize how raw JSON batch POST requests are sent.
type BatchPoster interface {
	PostBatch(ctx context.Context, endpoint string, body []byte) ([]byte, error)
}

// BatchClientOptions configures client-side RPC request coalescing.
type BatchClientOptions struct {
	// Endpoint is the batch HTTP POST path (default "/_rpc/batch").
	Endpoint string
	// Window is how long concurrent requests are coalesced before flushing (default 5ms).
	Window time.Duration
	// MaxBatchSize flushes immediately once this many calls accumulate (default 20).
	MaxBatchSize int
}

func normalizeBatchClientOptions(opts BatchClientOptions) BatchClientOptions {
	if opts.Endpoint == "" {
		opts.Endpoint = defaultBatchEndpoint
	}
	if opts.Window <= 0 {
		opts.Window = defaultBatchWindow
	}
	if opts.MaxBatchSize <= 0 {
		opts.MaxBatchSize = defaultBatchClientMaxSize
	}
	return opts
}

type batchClientRequest struct {
	ID        string          `json:"id"`
	Procedure string          `json:"procedure"`
	Input     json.RawMessage `json:"input"`
}

type batchClientResponse struct {
	ID     string          `json:"id"`
	Status int             `json:"status"`
	Body   json.RawMessage `json:"body,omitempty"`
	Error  string          `json:"error,omitempty"`
}

type batchItemResult struct {
	body []byte
	err  error
}

type batchItem struct {
	id       string
	procName string
	rawIn    []byte
	ctx      context.Context
	done     chan batchItemResult
}

type batchCoalescer struct {
	opts   BatchClientOptions
	poster func(ctx context.Context, endpoint string, rawBody []byte) (transportResponse, error)

	seq     atomic.Uint64
	mu      sync.Mutex
	pending []*batchItem
	timer   *time.Timer
}

func newBatchCoalescer(
	opts BatchClientOptions,
	poster func(ctx context.Context, endpoint string, rawBody []byte) (transportResponse, error),
) *batchCoalescer {
	norm := normalizeBatchClientOptions(opts)
	if poster == nil {
		poster = postBatchTransport
	}
	return &batchCoalescer{
		opts:   norm,
		poster: poster,
	}
}

func (bc *batchCoalescer) enqueue(ctx context.Context, procName string, rawIn []byte) ([]byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	rawCopy := make([]byte, len(rawIn))
	copy(rawCopy, rawIn)
	if len(bytes.TrimSpace(rawCopy)) == 0 {
		rawCopy = []byte("null")
	}

	item := &batchItem{
		id:       strconv.FormatUint(bc.seq.Add(1), 10),
		procName: procName,
		rawIn:    rawCopy,
		ctx:      ctx,
		done:     make(chan batchItemResult, 1),
	}

	var immediate []*batchItem
	bc.mu.Lock()
	bc.pending = append(bc.pending, item)
	if len(bc.pending) >= bc.opts.MaxBatchSize {
		immediate = bc.pending
		bc.pending = nil
		if bc.timer != nil {
			bc.timer.Stop()
			bc.timer = nil
		}
	} else if bc.timer == nil {
		if devhook.Enabled && devhook.TasksEnabled() {
			bc.timer = devhook.AfterFunc(bc.opts.Window, "rpc", "batch", bc.flush)
		} else {
			bc.timer = time.AfterFunc(bc.opts.Window, bc.flush)
		}
	}
	bc.mu.Unlock()

	if len(immediate) > 0 {
		go bc.dispatch(immediate)
	}

	select {
	case res := <-item.done:
		return res.body, res.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (bc *batchCoalescer) flush() {
	bc.mu.Lock()
	items := bc.pending
	bc.pending = nil
	bc.timer = nil
	bc.mu.Unlock()

	if len(items) == 0 {
		return
	}
	bc.dispatch(items)
}

func (bc *batchCoalescer) dispatch(items []*batchItem) {
	active := make([]*batchItem, 0, len(items))
	for _, it := range items {
		if err := it.ctx.Err(); err != nil {
			it.done <- batchItemResult{err: err}
			continue
		}
		active = append(active, it)
	}
	if len(active) == 0 {
		return
	}

	reqs := make([]batchClientRequest, len(active))
	byID := make(map[string]*batchItem, len(active))
	for i, it := range active {
		reqs[i] = batchClientRequest{
			ID:        it.id,
			Procedure: it.procName,
			Input:     json.RawMessage(it.rawIn),
		}
		byID[it.id] = it
	}

	payload, err := marshalJSON(reqs)
	if err != nil {
		failErr := errcode.New(errcode.RPCBadRequest, "failed to encode batch request", err)
		for _, it := range active {
			it.done <- batchItemResult{err: failErr}
		}
		return
	}

	// Derive the shared transport context without cancelling on any single caller,
	// preserving base URL, HTTP client, Client config, and QueryCache values.
	batchCtx := context.WithoutCancel(active[0].ctx)
	tr, err := bc.poster(batchCtx, bc.opts.Endpoint, payload)
	if err != nil {
		for _, it := range active {
			it.done <- batchItemResult{err: err}
		}
		return
	}

	inspectTransportResponse(batchCtx, tr)
	if tr.StatusCode < 200 || tr.StatusCode >= 300 {
		httpErr := decodeBatchHTTPError(tr.StatusCode, tr.Body)
		for _, it := range active {
			it.done <- batchItemResult{err: httpErr}
		}
		return
	}

	var resps []batchClientResponse
	if err := unmarshalJSON(tr.Body, &resps); err != nil {
		decErr := errcode.New(errcode.RPCBadRequest, "failed to decode batch response", err)
		for _, it := range active {
			it.done <- batchItemResult{err: decErr}
		}
		return
	}

	for _, br := range resps {
		it, ok := byID[br.ID]
		if !ok {
			continue
		}
		delete(byID, br.ID)
		if br.Status >= 200 && br.Status < 300 {
			it.done <- batchItemResult{body: []byte(br.Body)}
		} else {
			it.done <- batchItemResult{err: decodeBatchItemError(br)}
		}
	}

	for _, it := range byID {
		it.done <- batchItemResult{
			err: errcode.New(errcode.RPCInternal, "missing rpc batch response for "+it.procName, nil),
		}
	}
}

func decodeBatchHTTPError(status int, body []byte) error {
	var se StatusError
	if len(body) > 0 && unmarshalJSON(body, &se) == nil && (se.Code != "" || se.Message != "") {
		if se.Status == 0 {
			se.Status = status
		}
		return &se
	}
	return &StatusError{
		Status:  status,
		Code:    batchStatusCode(status),
		Message: "rpc batch request failed",
	}
}

func decodeBatchItemError(br batchClientResponse) error {
	var se StatusError
	if len(br.Body) > 0 && unmarshalJSON(br.Body, &se) == nil && (se.Code != "" || se.Message != "") {
		if se.Status == 0 {
			se.Status = br.Status
		}
		return &se
	}
	msg := br.Error
	if msg == "" {
		msg = "rpc request failed"
	}
	return &StatusError{
		Status:  br.Status,
		Code:    batchStatusCode(br.Status),
		Message: msg,
	}
}

func batchStatusCode(status int) string {
	switch status {
	case 400:
		return string(errcode.RPCBadRequest)
	case 403:
		return string(errcode.RPCCSRF)
	case 413:
		return string(errcode.RPCTooLarge)
	case 504:
		return string(errcode.RPCTimeout)
	default:
		return string(errcode.RPCInternal)
	}
}

// WithBatching configures an rpc.Client to coalesce concurrent Query and Action
// calls within opts.Window (or up to opts.MaxBatchSize) into a single HTTP POST
// request to opts.Endpoint (default "/_rpc/batch").
func WithBatching(opts BatchClientOptions) ClientOption {
	bc := newBatchCoalescer(opts, postBatchTransport)
	return func(c *clientConfig) {
		c.batcher = bc
	}
}

// BatchTransport coalesces concurrent RPC calls into single HTTP batch POST
// requests targeting rpc.BatchHandler.
type BatchTransport struct {
	base Transport
	bc   *batchCoalescer
}

// NewBatchTransport constructs a BatchTransport that coalesces concurrent
// KindQuery and KindAction calls within opts.Window (or opts.MaxBatchSize) into
// a single batch request. If base implements BatchPoster, batch POST payloads
// are sent through base.PostBatch; otherwise the default HTTP/fetch transport
// is used. KindStream and KindUpload calls bypass batching and delegate to base
// when non-nil.
func NewBatchTransport(base Transport, opts BatchClientOptions) *BatchTransport {
	var poster func(ctx context.Context, endpoint string, rawBody []byte) (transportResponse, error)
	if bp, ok := base.(BatchPoster); ok && bp != nil {
		poster = func(ctx context.Context, endpoint string, rawBody []byte) (transportResponse, error) {
			body, err := bp.PostBatch(ctx, endpoint, rawBody)
			if err != nil {
				return transportResponse{}, err
			}
			return transportResponse{
				StatusCode: 200,
				Body:       body,
			}, nil
		}
	}
	return &BatchTransport{
		base: base,
		bc:   newBatchCoalescer(opts, poster),
	}
}

// Call executes an RPC call, coalescing KindQuery and KindAction calls with
// concurrent siblings in the same batch window. Its signature matches
// TransportFunc so it can be passed directly to WithTransport(ctx, bt.Call).
func (bt *BatchTransport) Call(ctx context.Context, procName string, kind ProcedureKind, codec Codec, in any, outPtr any) error {
	if bt == nil {
		return errcode.New(errcode.RPCBadRequest, "batch transport is nil", nil)
	}
	if codec == nil {
		codec = defaultCodec
	}
	if kind != KindQuery && kind != KindAction {
		if bt.base != nil {
			return bt.base.Call(ctx, procName, kind, codec, in, outPtr)
		}
		return errcode.New(errcode.RPCBadRequest, "cannot batch non-unary rpc procedure: "+procName, nil)
	}

	rawIn, err := codec.Marshal(in)
	if err != nil {
		return errcode.New(errcode.RPCBadRequest, "failed to encode rpc input", err)
	}
	body, err := bt.bc.enqueue(ctx, procName, rawIn)
	if err != nil {
		return err
	}
	if outPtr == nil || len(body) == 0 {
		return nil
	}
	if err := codec.Unmarshal(body, outPtr); err != nil {
		return errcode.New(errcode.RPCBadRequest, "failed to decode rpc response", err)
	}
	return nil
}
