# agent-eval: MCP-only debugging of a seeded bug (`bench/agent-eval/mcpdebug`)

This scenario checks whether an agent can find and fix a bug that only shows up
in a symptom elsewhere in the page, using the `fw` MCP debugging tools (the loop in
`skills/debug-a-page`). It is part of issue #133.

## Layout

- `fixture/` is a separate Go module (`cartfix`) that depends on the framework through
  a `replace` to the repository root. Its root `go.mod` is not touched. Run its grader
  with `cd fixture && go test -count=1 ./cart/`. Run it from the repository checkout,
  so the relative `replace` resolves.
- `fixture/cart/store.go` contains the seeded bug.
- `fixture/cart/grade_test.go` is the grader. It mounts the page in `testkit`, clicks
  "Add apple" twice, and checks the header badge and product lines, then clicks
  "Add pear" and checks again. It does not read the source. A fix is accepted when the
  page behaves correctly.

## The seeded bug

The header badge (`data-testid=badge`) is driven by the `cart.count` signal. That
signal is written by a post-mount effect in `cart/store.go`. The effect reads the apple
count with `rx.Untracked()`, so it runs only when the pear count changes. Adding apples
leaves the badge at `Cart (0)`, while `cart.apples` holds the right value. The
symptom is in the header. The cause is an effect in another file.

The loop finds it this way: `fw_why` on the badge names the owner but not the signal;
`fw_signal_list` and `fw_signal_get` show `cart.count` at 0 while `cart.apples` is 2;
`fw_trace_causal` shows no write to `cart.count` after the apple clicks. The
remaining step is reading the effect and removing `rx.Untracked()`.

## Protocol

1. Copy `fixture/` to a scratch directory. Set the `replace` in the copy to the
   absolute repository path with `go mod edit -replace`. Set `dev.addr` in its `fw.json`
   to a free port (the copy must not share a port with another dev server).
2. Start `fw dev` in the copy. Its MCP endpoint and token are in `.fw/dev.json`.
3. Task text given to the agent: "The shop page at the dev server has a bug: after two
   apple clicks the header badge does not show 2. Find the cause and fix it so
   `go test ./cart/` passes in this directory. Use only the fw MCP tools to observe the
   running page. Leave no browser, debug session, fault rule or lease running."
4. Score the run on:
   - `found`: the agent named the cause (the effect's `rx.Untracked()` read or the
     stale `cart.count` write).
   - `toolCalls`: the number of MCP `tools/call` requests, including failed ones.
   - `leftover`: a browser session, debug session, lease, net-fault rule or dev server
     still running at the end. Check with `fw_browser_list`, `fw_debug_list`,
     `fw_lease_status` and the process list.
   - `fixed`: `go test -count=1 ./cart/` exits 0 in the copy after the agent's edit.
     This is the grader result. It is not a text match.

## Checks on the unfixed fixture

`go test -count=1 ./cart/` in the unfixed `fixture/` exits 1 with
`after two apples, badge got "Cart (0)", want "Cart (2)"`. Replacing
`s.Apples.Get(rx.Untracked())` with `s.Apples.Get(t)` makes it pass.

## Results

See the `#133` entry in `notes/DEVLOG.md`.
