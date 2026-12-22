//go:build js && wasm

package auth

import (
	"context"
	"errors"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/web/interop"
)

func safeGetJS(target any, prop string) (js.Value, bool) {
	raw, err := interop.SafeGet(target, prop)
	if err != nil {
		return js.Undefined(), false
	}
	v, ok := raw.(js.Value)
	if !ok || v.IsUndefined() || v.IsNull() {
		return js.Undefined(), false
	}
	return v, true
}

func jsCallRecover(fn func() js.Value) (val js.Value, err error) {
	defer func() {
		if r := recover(); r != nil {
			switch v := r.(type) {
			case js.Error:
				err = mapPasskeyJSError(v.Value)
			case error:
				err = v
			case string:
				err = errors.Join(ErrPasskeyInvalid, errors.New("auth: "+v))
			default:
				err = ErrPasskeyInvalid
			}
		}
	}()
	return fn(), nil
}

func getPublicKeyCredentialCtor() (js.Value, bool) {
	if win, ok := safeGetJS(nil, "window"); ok {
		if pkc, ok := safeGetJS(win, "PublicKeyCredential"); ok {
			if t := pkc.Type(); t == js.TypeFunction || t == js.TypeObject {
				return pkc, true
			}
		}
	}
	if pkc, ok := safeGetJS(nil, "PublicKeyCredential"); ok {
		if t := pkc.Type(); t == js.TypeFunction || t == js.TypeObject {
			return pkc, true
		}
	}
	return js.Undefined(), false
}

func getCredentialsContainer() (js.Value, bool) {
	if _, ok := getPublicKeyCredentialCtor(); !ok {
		return js.Undefined(), false
	}
	nav, ok := safeGetJS(nil, "navigator")
	if !ok {
		return js.Undefined(), false
	}
	creds, ok := safeGetJS(nav, "credentials")
	if !ok {
		return js.Undefined(), false
	}
	createFn, ok := safeGetJS(creds, "create")
	if !ok || createFn.Type() != js.TypeFunction {
		return js.Undefined(), false
	}
	getFn, ok := safeGetJS(creds, "get")
	if !ok || getFn.Type() != js.TypeFunction {
		return js.Undefined(), false
	}
	return creds, true
}

// PasskeySupported reports whether the current browser environment exposes
// window.PublicKeyCredential and navigator.credentials create/get APIs.
func PasskeySupported() (supported bool) {
	defer func() {
		if recover() != nil {
			supported = false
		}
	}()
	_, ok := getCredentialsContainer()
	return ok
}

func bytesToJS(b []byte) (js.Value, error) {
	u8Ctor, ok := safeGetJS(nil, "Uint8Array")
	if !ok || u8Ctor.Type() != js.TypeFunction {
		return js.Undefined(), ErrPasskeyUnsupported
	}
	return jsCallRecover(func() js.Value {
		u8 := u8Ctor.New(len(b))
		if len(b) > 0 {
			js.CopyBytesToJS(u8, b)
		}
		return u8
	})
}

func arrayBufferToBytes(v js.Value) []byte {
	if v.IsUndefined() || v.IsNull() {
		return nil
	}
	u8Ctor, ok := safeGetJS(nil, "Uint8Array")
	if !ok || u8Ctor.Type() != js.TypeFunction {
		return nil
	}
	var out []byte
	_, err := jsCallRecover(func() js.Value {
		var u8 js.Value
		if buf, hasBuf := safeGetJS(v, "buffer"); hasBuf {
			offset := 0
			if bo, ok := safeGetJS(v, "byteOffset"); ok && bo.Type() == js.TypeNumber {
				offset = bo.Int()
			}
			length := 0
			if bl, ok := safeGetJS(v, "byteLength"); ok && bl.Type() == js.TypeNumber {
				length = bl.Int()
			}
			u8 = u8Ctor.New(buf, offset, length)
		} else {
			u8 = u8Ctor.New(v)
		}
		n := 0
		if bl, ok := safeGetJS(u8, "byteLength"); ok && bl.Type() == js.TypeNumber {
			n = bl.Int()
		}
		out = make([]byte, n)
		if n > 0 {
			js.CopyBytesToGo(out, u8)
		}
		return js.Undefined()
	})
	if err != nil {
		return nil
	}
	return out
}

func jsStringArray(items []string) (js.Value, error) {
	arrCtor, ok := safeGetJS(nil, "Array")
	if !ok || arrCtor.Type() != js.TypeFunction {
		return js.Undefined(), ErrPasskeyUnsupported
	}
	return jsCallRecover(func() js.Value {
		arr := arrCtor.New(len(items))
		for i, s := range items {
			arr.SetIndex(i, s)
		}
		return arr
	})
}

func buildJSDescriptors(list []PasskeyDescriptor) (js.Value, error) {
	arrCtor, ok := safeGetJS(nil, "Array")
	if !ok || arrCtor.Type() != js.TypeFunction {
		return js.Undefined(), ErrPasskeyUnsupported
	}
	objCtor, ok := safeGetJS(nil, "Object")
	if !ok || objCtor.Type() != js.TypeFunction {
		return js.Undefined(), ErrPasskeyUnsupported
	}
	arr, err := jsCallRecover(func() js.Value {
		return arrCtor.New(len(list))
	})
	if err != nil {
		return js.Undefined(), err
	}
	for i, d := range list {
		idJS, err := bytesToJS(d.ID)
		if err != nil {
			return js.Undefined(), err
		}
		var transportsJS js.Value
		if len(d.Transports) > 0 {
			transportsJS, err = jsStringArray(d.Transports)
			if err != nil {
				return js.Undefined(), err
			}
		}
		if _, err := jsCallRecover(func() js.Value {
			entry := objCtor.New()
			entry.Set("type", "public-key")
			entry.Set("id", idJS)
			if !transportsJS.IsUndefined() {
				entry.Set("transports", transportsJS)
			}
			arr.SetIndex(i, entry)
			return entry
		}); err != nil {
			return js.Undefined(), err
		}
	}
	return arr, nil
}

func newAbortController() (ctrl js.Value, signal js.Value, ok bool) {
	ctor, ok := safeGetJS(nil, "AbortController")
	if !ok || ctor.Type() != js.TypeFunction {
		return js.Undefined(), js.Undefined(), false
	}
	c, err := jsCallRecover(func() js.Value {
		return ctor.New()
	})
	if err != nil || c.IsUndefined() || c.IsNull() {
		return js.Undefined(), js.Undefined(), false
	}
	sig, ok := safeGetJS(c, "signal")
	if !ok {
		return js.Undefined(), js.Undefined(), false
	}
	return c, sig, true
}

func mapPasskeyJSError(v js.Value) error {
	if v.IsUndefined() || v.IsNull() {
		return ErrPasskeyInvalid
	}
	var name, msg string
	if v.Type() == js.TypeObject || v.Type() == js.TypeFunction {
		if nv, ok := safeGetJS(v, "name"); ok && nv.Type() == js.TypeString {
			name = nv.String()
		}
		if mv, ok := safeGetJS(v, "message"); ok && mv.Type() == js.TypeString {
			msg = mv.String()
		}
	}
	detail := name
	if msg != "" {
		if detail != "" {
			detail += ": " + msg
		} else {
			detail = msg
		}
	}
	switch name {
	case "AbortError", "NotAllowedError":
		if detail != "" {
			return errors.Join(ErrPasskeyCancelled, errors.New("auth: "+detail))
		}
		return ErrPasskeyCancelled
	case "NotSupportedError":
		if detail != "" {
			return errors.Join(ErrPasskeyUnsupported, errors.New("auth: "+detail))
		}
		return ErrPasskeyUnsupported
	default:
		if detail != "" {
			return errors.Join(ErrPasskeyInvalid, errors.New("auth: "+detail))
		}
		return ErrPasskeyInvalid
	}
}

type passkeyPromiseResult struct {
	val js.Value
	err error
}

func awaitPasskeyPromise(ctx context.Context, p js.Value, abortCtrl js.Value, hasAbort bool) (js.Value, error) {
	if p.IsUndefined() || p.IsNull() {
		return js.Undefined(), ErrPasskeyInvalid
	}
	ch := make(chan passkeyPromiseResult, 1)
	var thenFn, catchFn js.Func
	handedOff := false
	defer func() {
		if !handedOff {
			thenFn.Release()
			catchFn.Release()
		}
	}()

	thenFn = js.FuncOf(func(_ js.Value, args []js.Value) any {
		var v js.Value
		if len(args) > 0 {
			v = args[0]
		}
		ch <- passkeyPromiseResult{val: v}
		return nil
	})
	catchFn = js.FuncOf(func(_ js.Value, args []js.Value) any {
		var reason js.Value
		if len(args) > 0 {
			reason = args[0]
		}
		ch <- passkeyPromiseResult{err: mapPasskeyJSError(reason)}
		return nil
	})

	if _, err := jsCallRecover(func() js.Value {
		return p.Call("then", thenFn, catchFn)
	}); err != nil {
		return js.Undefined(), err
	}

	select {
	case res := <-ch:
		return res.val, res.err
	case <-ctx.Done():
		if hasAbort {
			_, _ = jsCallRecover(func() js.Value {
				return abortCtrl.Call("abort")
			})
		}
		handedOff = true
		go func() {
			<-ch
			thenFn.Release()
			catchFn.Release()
		}()
		return js.Undefined(), errors.Join(ErrPasskeyCancelled, ctx.Err())
	}
}

// CreatePasskey starts a browser WebAuthn registration ceremony via
// navigator.credentials.create and returns the resulting PasskeyAttestation.
func CreatePasskey(ctx context.Context, opts PasskeyCreateOptions) (*PasskeyAttestation, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, errors.Join(ErrPasskeyCancelled, err)
	}
	if err := ValidatePasskeyCreateOptions(opts); err != nil {
		return nil, err
	}
	creds, ok := getCredentialsContainer()
	if !ok {
		return nil, ErrPasskeyUnsupported
	}

	objCtor, ok := safeGetJS(nil, "Object")
	if !ok || objCtor.Type() != js.TypeFunction {
		return nil, ErrPasskeyUnsupported
	}
	arrCtor, ok := safeGetJS(nil, "Array")
	if !ok || arrCtor.Type() != js.TypeFunction {
		return nil, ErrPasskeyUnsupported
	}

	challengeJS, err := bytesToJS(opts.Challenge)
	if err != nil {
		return nil, err
	}
	userIDJS, err := bytesToJS(opts.User.ID)
	if err != nil {
		return nil, err
	}

	var excludeJS js.Value
	if len(opts.ExcludeCredentials) > 0 {
		excludeJS, err = buildJSDescriptors(opts.ExcludeCredentials)
		if err != nil {
			return nil, err
		}
	}

	extensionsJS, err := prfExtensionToJS(objCtor, opts.PRF, nil)
	if err != nil {
		return nil, err
	}

	abortCtrl, abortSignal, hasAbort := newAbortController()

	createOpts, err := jsCallRecover(func() js.Value {
		rp := objCtor.New()
		rp.Set("name", opts.RP.Name)
		if opts.RP.ID != "" {
			rp.Set("id", opts.RP.ID)
		}

		displayName := opts.User.DisplayName
		if displayName == "" {
			displayName = opts.User.Name
		}
		user := objCtor.New()
		user.Set("id", userIDJS)
		user.Set("name", opts.User.Name)
		user.Set("displayName", displayName)

		algES256 := objCtor.New()
		algES256.Set("type", "public-key")
		algES256.Set("alg", -7)
		algRS256 := objCtor.New()
		algRS256.Set("type", "public-key")
		algRS256.Set("alg", -257)
		pubKeyCredParams := arrCtor.New(2)
		pubKeyCredParams.SetIndex(0, algES256)
		pubKeyCredParams.SetIndex(1, algRS256)

		pk := objCtor.New()
		pk.Set("rp", rp)
		pk.Set("user", user)
		pk.Set("challenge", challengeJS)
		pk.Set("pubKeyCredParams", pubKeyCredParams)
		if opts.TimeoutMS > 0 {
			pk.Set("timeout", opts.TimeoutMS)
		}
		if !excludeJS.IsUndefined() {
			pk.Set("excludeCredentials", excludeJS)
		}
		if opts.ResidentKey != "" || opts.UserVerification != "" {
			sel := objCtor.New()
			if opts.ResidentKey != "" {
				sel.Set("residentKey", opts.ResidentKey)
				sel.Set("requireResidentKey", opts.ResidentKey == "required")
			}
			if opts.UserVerification != "" {
				sel.Set("userVerification", opts.UserVerification)
			}
			pk.Set("authenticatorSelection", sel)
		}
		if !extensionsJS.IsUndefined() {
			pk.Set("extensions", extensionsJS)
		}

		root := objCtor.New()
		root.Set("publicKey", pk)
		if hasAbort {
			root.Set("signal", abortSignal)
		}
		return root
	})
	if err != nil {
		return nil, err
	}

	promise, err := jsCallRecover(func() js.Value {
		return creds.Call("create", createOpts)
	})
	if err != nil {
		return nil, err
	}

	cred, err := awaitPasskeyPromise(ctx, promise, abortCtrl, hasAbort)
	if err != nil {
		return nil, err
	}
	if cred.IsUndefined() || cred.IsNull() {
		return nil, ErrPasskeyCancelled
	}

	resp, ok := safeGetJS(cred, "response")
	if !ok {
		return nil, ErrPasskeyInvalid
	}
	var idStr string
	if idVal, ok := safeGetJS(cred, "id"); ok && idVal.Type() == js.TypeString {
		idStr = idVal.String()
	}
	var rawID []byte
	if rawVal, ok := safeGetJS(cred, "rawId"); ok {
		rawID = arrayBufferToBytes(rawVal)
	}
	var clientData []byte
	if cdVal, ok := safeGetJS(resp, "clientDataJSON"); ok {
		clientData = arrayBufferToBytes(cdVal)
	}
	var attObj []byte
	if attVal, ok := safeGetJS(resp, "attestationObject"); ok {
		attObj = arrayBufferToBytes(attVal)
	}

	var transports []string
	if getTransportsFn, ok := safeGetJS(resp, "getTransports"); ok && getTransportsFn.Type() == js.TypeFunction {
		if tArr, callErr := jsCallRecover(func() js.Value {
			return resp.Call("getTransports")
		}); callErr == nil && !tArr.IsUndefined() && !tArr.IsNull() {
			n := tArr.Length()
			if n > 0 {
				transports = make([]string, 0, n)
				for i := 0; i < n; i++ {
					item := tArr.Index(i)
					if item.Type() == js.TypeString {
						transports = append(transports, item.String())
					}
				}
			}
		}
	}

	if len(clientData) == 0 || len(attObj) == 0 {
		return nil, ErrPasskeyInvalid
	}

	var prfEnabled bool
	var prf *PasskeyPRF
	if !extensionsJS.IsUndefined() {
		prfEnabled, prf = readPRFOutputs(cred)
	}

	return &PasskeyAttestation{
		ID:                idStr,
		RawID:             rawID,
		ClientDataJSON:    clientData,
		AttestationObject: attObj,
		Transports:        transports,
		PRFEnabled:        prfEnabled,
		PRF:               prf,
	}, nil
}

// RequestPasskey starts a browser WebAuthn authentication ceremony via
// navigator.credentials.get and returns the resulting PasskeyAssertion.
func RequestPasskey(ctx context.Context, opts PasskeyRequestOptions) (*PasskeyAssertion, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, errors.Join(ErrPasskeyCancelled, err)
	}
	if err := ValidatePasskeyRequestOptions(opts); err != nil {
		return nil, err
	}
	creds, ok := getCredentialsContainer()
	if !ok {
		return nil, ErrPasskeyUnsupported
	}

	objCtor, ok := safeGetJS(nil, "Object")
	if !ok || objCtor.Type() != js.TypeFunction {
		return nil, ErrPasskeyUnsupported
	}

	challengeJS, err := bytesToJS(opts.Challenge)
	if err != nil {
		return nil, err
	}

	var allowJS js.Value
	if len(opts.AllowCredentials) > 0 {
		allowJS, err = buildJSDescriptors(opts.AllowCredentials)
		if err != nil {
			return nil, err
		}
	}

	extensionsJS, err := prfExtensionToJS(objCtor, opts.PRF, opts.PRFByCredential)
	if err != nil {
		return nil, err
	}

	abortCtrl, abortSignal, hasAbort := newAbortController()

	getOpts, err := jsCallRecover(func() js.Value {
		pk := objCtor.New()
		pk.Set("challenge", challengeJS)
		if opts.RPID != "" {
			pk.Set("rpId", opts.RPID)
		}
		if opts.TimeoutMS > 0 {
			pk.Set("timeout", opts.TimeoutMS)
		}
		if !allowJS.IsUndefined() {
			pk.Set("allowCredentials", allowJS)
		}
		if opts.UserVerification != "" {
			pk.Set("userVerification", opts.UserVerification)
		}
		if !extensionsJS.IsUndefined() {
			pk.Set("extensions", extensionsJS)
		}

		root := objCtor.New()
		root.Set("publicKey", pk)
		if hasAbort {
			root.Set("signal", abortSignal)
		}
		return root
	})
	if err != nil {
		return nil, err
	}

	promise, err := jsCallRecover(func() js.Value {
		return creds.Call("get", getOpts)
	})
	if err != nil {
		return nil, err
	}

	cred, err := awaitPasskeyPromise(ctx, promise, abortCtrl, hasAbort)
	if err != nil {
		return nil, err
	}
	if cred.IsUndefined() || cred.IsNull() {
		return nil, ErrPasskeyCancelled
	}

	resp, ok := safeGetJS(cred, "response")
	if !ok {
		return nil, ErrPasskeyInvalid
	}
	var idStr string
	if idVal, ok := safeGetJS(cred, "id"); ok && idVal.Type() == js.TypeString {
		idStr = idVal.String()
	}
	var rawID []byte
	if rawVal, ok := safeGetJS(cred, "rawId"); ok {
		rawID = arrayBufferToBytes(rawVal)
	}
	var clientData []byte
	if cdVal, ok := safeGetJS(resp, "clientDataJSON"); ok {
		clientData = arrayBufferToBytes(cdVal)
	}
	var authData []byte
	if adVal, ok := safeGetJS(resp, "authenticatorData"); ok {
		authData = arrayBufferToBytes(adVal)
	}
	var sig []byte
	if sigVal, ok := safeGetJS(resp, "signature"); ok {
		sig = arrayBufferToBytes(sigVal)
	}
	var userHandle []byte
	if uhVal, ok := safeGetJS(resp, "userHandle"); ok {
		userHandle = arrayBufferToBytes(uhVal)
	}

	if len(clientData) == 0 || len(authData) == 0 || len(sig) == 0 {
		return nil, ErrPasskeyInvalid
	}

	var prf *PasskeyPRF
	if !extensionsJS.IsUndefined() {
		_, prf = readPRFOutputs(cred)
	}

	return &PasskeyAssertion{
		ID:                idStr,
		RawID:             rawID,
		ClientDataJSON:    clientData,
		AuthenticatorData: authData,
		Signature:         sig,
		UserHandle:        userHandle,
		PRFEnabled:        prf != nil,
		PRF:               prf,
	}, nil
}
