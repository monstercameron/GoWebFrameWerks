//go:build !js || !wasm

package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/rpc/grpcws"
)

type observation struct {
	Hop      string `json:"hop"`
	Protocol string `json:"protocol"`
	Method   string `json:"method"`
	Connect  string `json:"connectProtocol,omitempty"`
	Path     string `json:"path"`
}

func main() {
	observations := make(chan observation, 8)
	backend := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		observations <- observation{Hop: "proxy-to-backend", Protocol: r.Proto, Method: r.Method, Path: r.URL.Path}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "read request", http.StatusBadRequest)
			return
		}
		message, compressed, _, err := grpcws.DecodeLPM(body, grpcws.DefaultMaxMessageBytes)
		if err != nil || compressed {
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		response, err := grpcws.EncodeLPM(append([]byte("browser:"), message...), false)
		if err != nil {
			http.Error(w, "encode response", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/grpc")
		w.Header().Add("Trailer", "Grpc-Status")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(response)
		w.Header().Set("Grpc-Status", "0")
	}))
	backend.EnableHTTP2 = true
	backend.StartTLS()
	defer backend.Close()
	proxy := grpcws.NewUpstreamProxy(backend.URL, backend.Client())
	front := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/_fw/grpc-ws" {
			observations <- observation{Hop: "browser-to-edge", Protocol: r.Proto, Method: r.Method, Connect: r.Header.Get(":protocol"), Path: r.URL.Path}
			proxy.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, "<!doctype html><title>grpcws probe</title>")
	}))
	front.EnableHTTP2 = true
	enableExtendedConnect(front.Config)
	front.StartTLS()
	defer front.Close()

	if front.Certificate() == nil {
		log.Fatal("probe TLS certificate unavailable")
	}
	baseURL := "wss" + strings.TrimPrefix(front.URL, "https")
	ready, _ := json.Marshal(map[string]string{"url": baseURL})
	fmt.Printf("READY %s\n", ready)

	_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
	close(observations)
	for item := range observations {
		b, err := json.Marshal(item)
		if err != nil {
			log.Printf("marshal observation: %v", err)
			continue
		}
		fmt.Printf("OBS %s\n", b)
	}
}

func enableExtendedConnect(server *http.Server) {
	http2 := reflect.ValueOf(server).Elem().FieldByName("HTTP2")
	if !http2.IsValid() || http2.Kind() != reflect.Pointer {
		log.Fatal("Go runtime lacks HTTP/2 server configuration")
	}
	config := reflect.New(http2.Type().Elem())
	field := config.Elem().FieldByName("EnableConnectProtocol")
	if !field.IsValid() || !field.CanSet() || field.Kind() != reflect.Bool {
		log.Fatal("Go runtime lacks HTTP/2 Extended CONNECT support")
	}
	field.SetBool(true)
	http2.Set(config)
}
