//go:build !js || !wasm

package app

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// --- Async OTLP/HTTP JSON Exporter ---

type otlpTracesPayload struct {
	ResourceSpans []otlpResourceSpan `json:"resourceSpans"`
}

type otlpResourceSpan struct {
	Resource   otlpResource    `json:"resource"`
	ScopeSpans []otlpScopeSpan `json:"scopeSpans"`
}

type otlpResource struct {
	Attributes []otlpAttribute `json:"attributes"`
}

type otlpScopeSpan struct {
	Scope otlpScope  `json:"scope"`
	Spans []otlpSpan `json:"spans"`
}

type otlpScope struct {
	Name string `json:"name"`
}

type otlpSpan struct {
	TraceID           string          `json:"traceId"`
	SpanID            string          `json:"spanId"`
	ParentSpanID      string          `json:"parentSpanId,omitempty"`
	Name              string          `json:"name"`
	Kind              int             `json:"kind"`
	StartTimeUnixNano string          `json:"startTimeUnixNano"`
	EndTimeUnixNano   string          `json:"endTimeUnixNano"`
	Attributes        []otlpAttribute `json:"attributes,omitempty"`
	Status            otlpStatus      `json:"status"`
}

type otlpAttribute struct {
	Key   string       `json:"key"`
	Value otlpAnyValue `json:"value"`
}

type otlpAnyValue struct {
	StringValue *string `json:"stringValue,omitempty"`
	IntValue    *string `json:"intValue,omitempty"`
}

type otlpStatus struct {
	Code int `json:"code"`
}

func otlpStrAttr(k, v string) otlpAttribute {
	return otlpAttribute{Key: k, Value: otlpAnyValue{StringValue: &v}}
}

func otlpIntAttr(k string, v int64) otlpAttribute {
	s := strconv.FormatInt(v, 10)
	return otlpAttribute{Key: k, Value: otlpAnyValue{IntValue: &s}}
}

func otlpTracesURL(endpoint string) string {
	ep := strings.TrimRight(strings.TrimSpace(endpoint), "/")
	if ep == "" {
		return ""
	}
	if strings.HasSuffix(ep, "/v1/traces") {
		return ep
	}
	return ep + "/v1/traces"
}

type otlpExporter struct {
	url         string
	serviceName string
	buildHash   string
	client      *http.Client

	ch        chan otlpSpan
	flushCh   chan chan error
	stopCh    chan struct{}
	doneCh    chan struct{}
	closeOnce sync.Once
	closed    atomic.Bool
	dropped   atomic.Uint64
}

func newOTLPExporter(url, serviceName, buildHash string, hc *http.Client) *otlpExporter {
	if hc == nil {
		hc = &http.Client{Timeout: 5 * time.Second}
	}
	if serviceName == "" {
		serviceName = defaultServiceName
	}
	e := &otlpExporter{
		url:         url,
		serviceName: serviceName,
		buildHash:   buildHash,
		client:      hc,
		ch:          make(chan otlpSpan, otlpQueueCapacity),
		flushCh:     make(chan chan error, 8),
		stopCh:      make(chan struct{}),
		doneCh:      make(chan struct{}),
	}
	go e.run()
	return e
}

func (e *otlpExporter) enqueue(sp otlpSpan) {
	if e == nil || e.closed.Load() {
		return
	}
	select {
	case e.ch <- sp:
	default:
		// Drop oldest to avoid stalling request latency.
		select {
		case <-e.ch:
			e.dropped.Add(1)
		default:
		}
		select {
		case e.ch <- sp:
		default:
			e.dropped.Add(1)
		}
	}
}

func (e *otlpExporter) run() {
	defer close(e.doneCh)
	ticker := time.NewTicker(otlpFlushInterval)
	defer ticker.Stop()

	batch := make([]otlpSpan, 0, otlpBatchMax)
	drainAndSend := func() error {
		for {
			select {
			case sp := <-e.ch:
				batch = append(batch, sp)
				if len(batch) >= otlpBatchMax {
					if err := e.sendBatch(batch); err != nil {
						batch = batch[:0]
						return err
					}
					batch = batch[:0]
				}
			default:
				if len(batch) > 0 {
					err := e.sendBatch(batch)
					batch = batch[:0]
					return err
				}
				return nil
			}
		}
	}

	for {
		select {
		case sp := <-e.ch:
			batch = append(batch, sp)
			if len(batch) >= otlpBatchMax {
				_ = e.sendBatch(batch)
				batch = batch[:0]
			}
		case <-ticker.C:
			if len(batch) > 0 {
				_ = e.sendBatch(batch)
				batch = batch[:0]
			}
		case reply := <-e.flushCh:
			reply <- drainAndSend()
		case <-e.stopCh:
			_ = drainAndSend()
			return
		}
	}
}

func (e *otlpExporter) sendBatch(spans []otlpSpan) error {
	if len(spans) == 0 {
		return nil
	}
	resAttrs := []otlpAttribute{
		otlpStrAttr("service.name", e.serviceName),
	}
	if e.buildHash != "" {
		resAttrs = append(resAttrs, otlpStrAttr("service.version", e.buildHash))
	}
	payload := otlpTracesPayload{
		ResourceSpans: []otlpResourceSpan{
			{
				Resource: otlpResource{Attributes: resAttrs},
				ScopeSpans: []otlpScopeSpan{
					{
						Scope: otlpScope{Name: "gowebframewerks/app"},
						Spans: spans,
					},
				},
			},
		},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodPost, e.url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := e.client.Do(req)
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode >= 400 {
		return errcode.New(errcode.RPCInternal, "otlp export failed: "+resp.Status, nil)
	}
	return nil
}

func (e *otlpExporter) close(ctx context.Context) error {
	if e == nil {
		return nil
	}
	e.closeOnce.Do(func() {
		e.closed.Store(true)
		close(e.stopCh)
	})
	select {
	case <-e.doneCh:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// parseTraceParent extracts traceID and parentSpanID from a W3C traceparent
// header ("00-<32hex>-<16hex>-<2hex>").
func parseTraceParent(hdr string) (traceID, parentSpanID string) {
	hdr = strings.TrimSpace(hdr)
	if len(hdr) < 55 {
		return "", ""
	}
	parts := strings.Split(hdr, "-")
	if len(parts) != 4 || len(parts[1]) != 32 || len(parts[2]) != 16 {
		return "", ""
	}
	if !isLowerHex(parts[1]) || !isLowerHex(parts[2]) {
		return "", ""
	}
	return parts[1], parts[2]
}

func isLowerHex(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}
