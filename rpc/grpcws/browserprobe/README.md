# grpcws Chromium probe

This command runs the grpc-ws.v1 messaging, cancellation and drain fixtures in
an installed Chromium, once over RFC 8441 Extended CONNECT and once over HTTP/1.1
Upgrade. It uses `grpcws.UpstreamProxy` as the edge and a Go backend, and needs
no npm packages.

```
FW_CHROME=/usr/bin/google-chrome-stable GOTOOLCHAIN=go1.28rc1 go run ./rpc/grpcws/browserprobe
```

The exit status is 0 only when every lane's hops match its protocol. See
`docs/grpc-ws-v1.md` for the hop rules and the recorded results. Results apply
only to the tested Chromium, Go and proxy versions. A deployed ingress must
also advertise RFC 8441 on each hop.
