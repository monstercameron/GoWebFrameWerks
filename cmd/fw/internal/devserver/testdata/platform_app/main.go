//go:build js && wasm

// Command platform_app is the page the worker, storage, permission and passkey
// tests drive. Each function on the fx global runs one framework path and
// resolves to a short outcome.
package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"syscall/js"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/auth"
	"github.com/monstercameron/GoWebFrameWerks/parallel"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
	"github.com/monstercameron/GoWebFrameWerks/web/device"
	"github.com/monstercameron/GoWebFrameWerks/web/pwa"
)

type message struct {
	Message string `json:"message"`
}

var (
	procedures = rpc.NewRegistry()
	profile    = rpc.Query[message, message](procedures, "profile", rpc.WithStaleTime(time.Hour))

	tasks = parallel.NewRegistry()
	hello = parallel.Define(tasks, "hello", func(_ context.Context, in string) (string, error) {
		println("WORKER says " + in)
		return "hello " + in, nil
	})
	boom = parallel.Define(tasks, "boom", func(ctx context.Context, _ string) (string, error) {
		// A goroutine panic is not recovered by the pool: it ends the worker.
		go func() { panic("WORKER boom") }()
		<-ctx.Done()
		return "", ctx.Err()
	})
)

func export(fx js.Value, name string, fn func() (string, error)) {
	fx.Set(name, js.FuncOf(func(js.Value, []js.Value) any {
		var executor js.Func
		executor = js.FuncOf(func(_ js.Value, args []js.Value) any {
			resolve := args[0]
			go func() {
				defer executor.Release()
				out, err := fn()
				if err != nil {
					out = "error " + err.Error()
				}
				resolve.Invoke(out)
			}()
			return nil
		})
		return js.Global().Get("Promise").New(executor)
	}))
}

func main() {
	pool := parallel.NewPool(tasks, parallel.WithMaxWorkers(1))
	if js.Global().Get("window").IsUndefined() {
		if err := pool.ServeWorker(context.Background()); err != nil {
			println(err.Error())
		}
		return
	}
	ctx := rpc.WithQueryCache(context.Background())
	rpc.EnableCrossTabInvalidation(ctx, nil, "fx")
	work := pool.BindRuntime(context.Background())
	fx := js.Global().Get("Object").New()

	export(fx, "profile", func() (string, error) {
		reply, err := profile.Call(ctx, message{Message: "me"})
		return reply.Message, err
	})
	export(fx, "invalidate", func() (string, error) {
		return "sent", rpc.InvalidateAcrossTabs(ctx, nil, nil, "profile")
	})
	export(fx, "hello", func() (string, error) { return hello.Run(work, "tools") })
	export(fx, "boom", func() (string, error) {
		bounded, cancel := context.WithTimeout(work, 5*time.Second)
		defer cancel()
		_, err := boom.Run(bounded, "")
		if err != nil {
			return "failed", nil
		}
		return "no failure", nil
	})
	export(fx, "pwa", func() (string, error) {
		if _, err := pwa.Register(context.Background(), "/sw.js"); err != nil {
			return "", err
		}
		return "registered", nil
	})
	export(fx, "register", func() (string, error) {
		_, err := auth.CreatePasskey(context.Background(), auth.PasskeyCreateOptions{
			RP:               auth.PasskeyRP{Name: "fx"},
			User:             auth.PasskeyUser{ID: []byte("user-1"), Name: "ada", DisplayName: "Ada"},
			Challenge:        []byte("0123456789abcdef0123456789abcdef"),
			ResidentKey:      "required",
			UserVerification: "required",
			TimeoutMS:        5000,
		})
		return outcome(err), nil
	})
	export(fx, "login", func() (string, error) {
		_, err := auth.RequestPasskey(context.Background(), auth.PasskeyRequestOptions{
			Challenge:        []byte("fedcba9876543210fedcba9876543210"),
			UserVerification: "required",
			TimeoutMS:        5000,
		})
		return outcome(err), nil
	})
	// passkeyPRF registers a passkey and signs in with it, both with PRF
	// inputs, and reports what each step gave. No result leaves the page: the
	// report has lengths and comparisons only.
	export(fx, "passkeyPRF", func() (string, error) {
		return passkeyPRF(context.Background())
	})
	export(fx, "clipboard", func() (string, error) {
		_, err := device.ClipboardReadText(context.Background())
		if errors.Is(err, device.ErrPermissionDenied) {
			return "denied", nil
		}
		return outcome(err), nil
	})

	js.Global().Set("fx", fx)
	println("APP ready")
	select {}
}

type prfReport struct {
	Enabled       bool `json:"enabled"`       // PRFEnabled after creation
	Created       bool `json:"created"`       // results at creation
	SignedIn      bool `json:"signedIn"`      // results at sign-in
	SameAsCreated bool `json:"sameAsCreated"` // both gave the same First
	Stable        bool `json:"stable"`        // a second sign-in gives the same results
	SaltMatters   bool `json:"saltMatters"`   // First and Second differ
	ByCredential  bool `json:"byCredential"`  // PRFByCredential wins over PRF
	Unasked       bool `json:"unasked"`       // a sign-in without PRF gave results
	Leaked        bool `json:"leaked"`        // results are in text or JSON output
}

func passkeyPRF(ctx context.Context) (string, error) {
	inputs := &auth.PasskeyPRF{First: []byte("salt one"), Second: []byte("salt two")}
	made, err := auth.CreatePasskey(ctx, auth.PasskeyCreateOptions{
		RP:               auth.PasskeyRP{Name: "fx"},
		User:             auth.PasskeyUser{ID: []byte("user-prf"), Name: "grace"},
		Challenge:        []byte("0123456789abcdef0123456789abcdef"),
		ResidentKey:      "required",
		UserVerification: "required",
		TimeoutMS:        5000,
		PRF:              inputs,
	})
	if err != nil {
		return "", err
	}
	signIn := func(prf *auth.PasskeyPRF, by map[string]auth.PasskeyPRF) (*auth.PasskeyAssertion, error) {
		return auth.RequestPasskey(ctx, auth.PasskeyRequestOptions{
			Challenge:        []byte("fedcba9876543210fedcba9876543210"),
			AllowCredentials: []auth.PasskeyDescriptor{{ID: made.RawID}},
			UserVerification: "required",
			TimeoutMS:        5000,
			PRF:              prf,
			PRFByCredential:  by,
		})
	}
	one, err := signIn(inputs, nil)
	if err != nil {
		return "", err
	}
	two, err := signIn(inputs, nil)
	if err != nil {
		return "", err
	}
	swapped, err := signIn(inputs, map[string]auth.PasskeyPRF{made.ID: {First: inputs.Second}})
	if err != nil {
		return "", err
	}
	plain, err := signIn(nil, nil)
	if err != nil {
		return "", err
	}
	rep := prfReport{
		Enabled:  made.PRFEnabled,
		Created:  made.PRF != nil,
		SignedIn: one.PRFEnabled && one.PRF != nil && len(one.PRF.First) == 32 && len(one.PRF.Second) == 32,
		Unasked:  plain.PRFEnabled || plain.PRF != nil,
	}
	if rep.SignedIn && two.PRF != nil && swapped.PRF != nil {
		rep.SameAsCreated = rep.Created && bytes.Equal(made.PRF.First, one.PRF.First)
		rep.Stable = bytes.Equal(one.PRF.First, two.PRF.First) && bytes.Equal(one.PRF.Second, two.PRF.Second)
		rep.SaltMatters = !bytes.Equal(one.PRF.First, one.PRF.Second)
		rep.ByCredential = bytes.Equal(swapped.PRF.First, one.PRF.Second) && swapped.PRF.Second == nil
		payload, err := json.Marshal(one)
		if err != nil {
			return "", err
		}
		_, direct := json.Marshal(one.PRF)
		text := string(payload) + fmt.Sprintf("%v %+v %#v %x", one.PRF, *one, one.PRF, one.PRF) + fmt.Sprint(direct)
		rep.Leaked = direct == nil
		for _, form := range []string{
			auth.EncodeBase64URL(one.PRF.First), base64.StdEncoding.EncodeToString(one.PRF.First),
			fmt.Sprintf("%x", one.PRF.First), fmt.Sprint(one.PRF.First), string(one.PRF.First),
		} {
			rep.Leaked = rep.Leaked || strings.Contains(text, form)
		}
	}
	out, err := json.Marshal(rep)
	return string(out), err
}

func outcome(err error) string {
	switch {
	case err == nil:
		return "ok"
	case errors.Is(err, auth.ErrPasskeyCancelled):
		return "passkey cancelled"
	default:
		return "error " + err.Error()
	}
}
