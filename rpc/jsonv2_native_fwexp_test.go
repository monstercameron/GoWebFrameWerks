//go:build (!js || !wasm) && fwexp && go1.27

package rpc

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

type jsonv2Payload struct {
	ID     int               `json:"id"`
	Name   string            `json:"name"`
	Active bool              `json:"active"`
	Tags   []string          `json:"tags"`
	Meta   map[string]string `json:"meta"`
}

func TestUsingJSONv2AndCodecRoundTrip(t *testing.T) {
	if !UsingJSONv2() {
		t.Fatalf("UsingJSONv2() = false, want true under (!js || !wasm) && fwexp && go1.27")
	}

	var codec Codec = JSONv2Codec{}
	in := jsonv2Payload{
		ID:     42,
		Name:   "GoWebFrameWerks",
		Active: true,
		Tags:   []string{"go1.27", "jsonv2", "fwexp"},
		Meta:   map[string]string{"env": "exp", "tier": "native"},
	}

	raw, err := codec.Marshal(in)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}

	var out jsonv2Payload
	if err := codec.Unmarshal(raw, &out); err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}

	if out.ID != in.ID || out.Name != in.Name || out.Active != in.Active ||
		!slices.Equal(out.Tags, in.Tags) || out.Meta["env"] != "exp" || out.Meta["tier"] != "native" {
		t.Fatalf("round-trip mismatch: got %+v, want %+v", out, in)
	}

	// Verify defaultCodec also uses encoding/json/v2 strictness (rejects duplicate keys).
	var dup jsonv2Payload
	if err := defaultCodec.Unmarshal([]byte(`{"id":1,"id":2}`), &dup); err == nil {
		t.Fatalf("expected encoding/json/v2 to reject duplicate object member names")
	}
}

func TestHTTPHandlerEndToEndJSONv2(t *testing.T) {
	reg := NewRegistry()
	echoQuery := Query[jsonv2Payload, jsonv2Payload](reg, "exp.echo", AllowGET())
	saveAction := Action[jsonv2Payload, jsonv2Payload](reg, "exp.save", WithCodec(JSONv2Codec{}))

	Handle(reg, echoQuery, func(_ context.Context, in jsonv2Payload) (jsonv2Payload, error) {
		in.Name = "echo:" + in.Name
		return in, nil
	})
	Handle(reg, saveAction, func(_ context.Context, in jsonv2Payload) (jsonv2Payload, error) {
		in.ID++
		in.Tags = append(in.Tags, "saved")
		return in, nil
	})

	srv := httptest.NewServer(reg.HTTPHandler())
	defer srv.Close()

	// POST Query via defaultCodec (json/v2).
	reqBody, err := defaultCodec.Marshal(jsonv2Payload{ID: 7, Name: "query", Active: true})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := srv.Client().Post(srv.URL+"/_fw/rpc/exp.echo", "application/json", bytes.NewReader(reqBody))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("exp.echo status = %d, want 200", resp.StatusCode)
	}
	var gotQuery jsonv2Payload
	var buf bytes.Buffer
	if _, err := buf.ReadFrom(resp.Body); err != nil {
		t.Fatal(err)
	}
	if err := defaultCodec.Unmarshal(buf.Bytes(), &gotQuery); err != nil {
		t.Fatalf("decode echo response: %v (body=%s)", err, buf.String())
	}
	if gotQuery.ID != 7 || gotQuery.Name != "echo:query" || !gotQuery.Active {
		t.Fatalf("exp.echo got %+v", gotQuery)
	}

	// POST Action via explicit JSONv2Codec.
	actionBody, err := (JSONv2Codec{}).Marshal(jsonv2Payload{ID: 10, Name: "action", Tags: []string{"init"}})
	if err != nil {
		t.Fatal(err)
	}
	resp2, err := srv.Client().Post(srv.URL+"/_fw/rpc/exp.save", "application/json", bytes.NewReader(actionBody))
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("exp.save status = %d, want 200", resp2.StatusCode)
	}
	var buf2 bytes.Buffer
	if _, err := buf2.ReadFrom(resp2.Body); err != nil {
		t.Fatal(err)
	}
	var gotAction jsonv2Payload
	if err := (JSONv2Codec{}).Unmarshal(buf2.Bytes(), &gotAction); err != nil {
		t.Fatalf("decode save response: %v (body=%s)", err, buf2.String())
	}
	if gotAction.ID != 11 || !slices.Equal(gotAction.Tags, []string{"init", "saved"}) {
		t.Fatalf("exp.save got %+v", gotAction)
	}

	// Duplicate keys rejected by defaultCodec (json/v2) handler.
	resp3, err := srv.Client().Post(srv.URL+"/_fw/rpc/exp.echo", "application/json", strings.NewReader(`{"id":1,"id":2}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp3.Body.Close()
	if resp3.StatusCode != http.StatusBadRequest {
		t.Fatalf("duplicate key status = %d, want 400", resp3.StatusCode)
	}
}

func BenchmarkJSONv2MarshalUnmarshal(b *testing.B) {
	in := jsonv2Payload{
		ID:     12345,
		Name:   "benchmark-payload",
		Active: true,
		Tags:   []string{"alpha", "beta", "gamma", "delta"},
		Meta:   map[string]string{"k1": "v1", "k2": "v2", "k3": "v3"},
	}
	codec := JSONv2Codec{}
	var out jsonv2Payload
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		raw, err := codec.Marshal(&in)
		if err != nil {
			b.Fatal(err)
		}
		if err := codec.Unmarshal(raw, &out); err != nil {
			b.Fatal(err)
		}
	}
}
