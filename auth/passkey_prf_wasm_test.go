//go:build js && wasm

package auth

import (
	"bytes"
	"context"
	"syscall/js"
	"testing"
)

// fakeCredentials puts a navigator.credentials in place whose ceremonies
// record their options and answer with outputs as the extension results.
// outputs is a JavaScript function body.
func fakeCredentials(t *testing.T, outputs string) (seen js.Value) {
	t.Helper()
	g := js.Global()
	object := g.Get("Object")
	for name, value := range map[string]js.Value{
		"PublicKeyCredential": g.Get("Function").New(),
		"navigator": g.Get("Function").New(`
			const seen = {};
			const cred = (response) => {
				const c = { id: "aWQ", rawId: new Uint8Array([105, 100]).buffer, response };
				const outputs = new Function(` + js.Global().Get("JSON").Call("stringify", outputs).String() + `);
				if (outputs.toString().includes("return")) c.getClientExtensionResults = outputs;
				return Promise.resolve(c);
			};
			const b = new Uint8Array([1]).buffer;
			return { seen, credentials: {
				create(o) { seen.create = o.publicKey; return cred({ clientDataJSON: b, attestationObject: b }); },
				get(o) { seen.get = o.publicKey; return cred({ clientDataJSON: b, authenticatorData: b, signature: b }); },
			} };`).Invoke(),
	} {
		old := object.Call("getOwnPropertyDescriptor", g, name)
		desc := object.New()
		desc.Set("value", value)
		desc.Set("configurable", true)
		object.Call("defineProperty", g, name, desc)
		t.Cleanup(func() {
			if old.IsUndefined() {
				g.Get("Reflect").Call("deleteProperty", g, name)
				return
			}
			object.Call("defineProperty", g, name, old)
		})
	}
	return g.Get("navigator").Get("seen")
}

func prfCreateOptions(prf *PasskeyPRF) PasskeyCreateOptions {
	return PasskeyCreateOptions{
		RP: PasskeyRP{Name: "x"}, User: PasskeyUser{ID: []byte("1"), Name: "a"}, Challenge: make([]byte, 32), PRF: prf,
	}
}

func TestPasskeyPRFOutputs(t *testing.T) {
	for _, tc := range []struct {
		name, outputs          string
		enabled, first, second bool
	}{
		{"browser without extension results", ``, false, false, false},
		{"browser that throws", `throw new Error("no"); return {}`, false, false, false},
		{"browser without prf", `return {}`, false, false, false},
		{"authenticator without PRF", `return { prf: { enabled: false } }`, false, false, false},
		{"answers only at sign-in", `return { prf: { enabled: true } }`, true, false, false},
		{"empty results", `return { prf: { enabled: true, results: {} } }`, true, false, false},
		{"one result", `return { prf: { enabled: true, results: { first: new Uint8Array(32).fill(7).buffer } } }`, true, true, false},
		{"two results", `return { prf: { enabled: true, results: { first: new Uint8Array(32).fill(7).buffer, second: new Uint8Array(32).fill(8) } } }`, true, true, true},
		{"results without enabled", `return { prf: { results: { first: new Uint8Array(32).fill(7).buffer } } }`, true, true, false},
		{"short result", `return { prf: { enabled: true, results: { first: new ArrayBuffer(0) } } }`, true, false, false},
		{"text result", `return { prf: { enabled: true, results: { first: "BwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwc" } } }`, true, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fakeCredentials(t, tc.outputs)
			check := func(step string, enabled, wantEnabled bool, prf *PasskeyPRF) {
				t.Helper()
				if enabled != wantEnabled || (prf != nil) != tc.first {
					t.Fatalf("%s: got enabled %v, results %v; want %v, %v", step, enabled, prf != nil, wantEnabled, tc.first)
				}
				if prf == nil {
					return
				}
				if !prf.result || !bytes.Equal(prf.First, bytes.Repeat([]byte{7}, 32)) {
					t.Errorf("%s: First is wrong or not marked as a result", step)
				}
				if tc.second != bytes.Equal(prf.Second, bytes.Repeat([]byte{8}, 32)) || tc.second != (prf.Second != nil) {
					t.Errorf("%s: Second is wrong", step)
				}
			}
			salt := &PasskeyPRF{First: []byte("s")}
			made, err := CreatePasskey(context.Background(), prfCreateOptions(salt))
			if err != nil {
				t.Fatal(err)
			}
			check("create", made.PRFEnabled, tc.enabled, made.PRF)
			got, err := RequestPasskey(context.Background(), PasskeyRequestOptions{Challenge: make([]byte, 32), PRF: salt})
			if err != nil {
				t.Fatal(err)
			}
			check("request", got.PRFEnabled, tc.first, got.PRF)

			// Results nobody asked for are not picked up.
			if made, err = CreatePasskey(context.Background(), prfCreateOptions(nil)); err != nil || made.PRFEnabled || made.PRF != nil {
				t.Errorf("create without PRF: got enabled %v, results %v, %v", made.PRFEnabled, made.PRF != nil, err)
			}
		})
	}
}

func TestPasskeyPRFExtensionInputs(t *testing.T) {
	seen := fakeCredentials(t, `return {}`)
	// describe turns the buffers into text, so that the shapes compare as JSON.
	describe := js.Global().Get("Function").New("o", `return JSON.stringify(o.extensions === undefined ? null : o.extensions,
		(k, v) => v instanceof Uint8Array ? new TextDecoder().decode(v) : v)`)
	create := func(prf *PasskeyPRF) string {
		if _, err := CreatePasskey(context.Background(), prfCreateOptions(prf)); err != nil {
			t.Fatal(err)
		}
		return describe.Invoke(seen.Get("create")).String()
	}
	request := func(prf *PasskeyPRF, by map[string]PasskeyPRF) string {
		if _, err := RequestPasskey(context.Background(), PasskeyRequestOptions{
			Challenge: make([]byte, 32), PRF: prf, PRFByCredential: by, AllowCredentials: []PasskeyDescriptor{{ID: []byte("id")}},
		}); err != nil {
			t.Fatal(err)
		}
		return describe.Invoke(seen.Get("get")).String()
	}
	both := &PasskeyPRF{First: []byte("a"), Second: []byte("b")}
	for _, tc := range []struct{ name, got, want string }{
		{"create, no PRF", create(nil), `null`},
		{"create, support only", create(&PasskeyPRF{}), `{"prf":{}}`},
		{"create, one", create(&PasskeyPRF{First: []byte("a")}), `{"prf":{"eval":{"first":"a"}}}`},
		{"create, two", create(both), `{"prf":{"eval":{"first":"a","second":"b"}}}`},
		{"request, no PRF", request(nil, nil), `null`},
		{"request, two", request(both, nil), `{"prf":{"eval":{"first":"a","second":"b"}}}`},
		{"request, by credential", request(nil, map[string]PasskeyPRF{"aWQ": *both}), `{"prf":{"evalByCredential":{"aWQ":{"first":"a","second":"b"}}}}`},
	} {
		if tc.got != tc.want {
			t.Errorf("%s: got %s, want %s", tc.name, tc.got, tc.want)
		}
	}
}
