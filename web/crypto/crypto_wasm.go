//go:build js && wasm

package crypto

import (
	"context"
	"errors"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
	"github.com/monstercameron/GoWebFrameWerks/web/interop"
)

const maxGetRandomValuesBytes = 65536

func jsCryptoObj() (js.Value, error) {
	raw, err := interop.SafeGet(nil, "crypto")
	if err != nil {
		return js.Undefined(), ErrUnavailable
	}
	v, ok := raw.(js.Value)
	if !ok || v.IsUndefined() || v.IsNull() {
		return js.Undefined(), ErrUnavailable
	}
	return v, nil
}

func jsSubtleObj() (js.Value, error) {
	jsCrypto, err := jsCryptoObj()
	if err != nil {
		return js.Undefined(), err
	}
	raw, err := interop.SafeGet(jsCrypto, "subtle")
	if err != nil {
		return js.Undefined(), ErrUnavailable
	}
	v, ok := raw.(js.Value)
	if !ok || v.IsUndefined() || v.IsNull() {
		return js.Undefined(), ErrUnavailable
	}
	return v, nil
}

func jsCallRecover(fn func() js.Value) (val js.Value, err error) {
	defer func() {
		if r := recover(); r != nil {
			switch v := r.(type) {
			case js.Error:
				err = errors.New("crypto: " + v.Error())
			case error:
				err = v
			default:
				err = errors.New("crypto: js exception")
			}
		}
	}()
	return fn(), nil
}

func bytesToJS(b []byte) js.Value {
	u8 := js.Global().Get("Uint8Array").New(len(b))
	if len(b) > 0 {
		js.CopyBytesToJS(u8, b)
	}
	return u8
}

func arrayBufferToBytes(ab js.Value) []byte {
	if ab.IsUndefined() || ab.IsNull() {
		return []byte{}
	}
	u8 := js.Global().Get("Uint8Array").New(ab)
	n := u8.Get("byteLength").Int()
	out := make([]byte, n)
	if n > 0 {
		js.CopyBytesToGo(out, u8)
	}
	return out
}

func jsStringArray(items ...string) js.Value {
	arr := js.Global().Get("Array").New(len(items))
	for i, s := range items {
		arr.SetIndex(i, s)
	}
	return arr
}

type promiseResult struct {
	val js.Value
	err error
}

func awaitPromise(ctx context.Context, p js.Value) (js.Value, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return js.Undefined(), err
	}
	devhook.AssertNotInEventDispatch(ctx, "crypto.awaitPromise")
	if jsutil.InEventDispatch(ctx) {
		return js.Undefined(), jsutil.ErrBlockingInEventHandler
	}
	ch := make(chan promiseResult, 1)
	var thenFn, catchFn js.Func
	thenFn = js.FuncOf(func(_ js.Value, args []js.Value) any {
		var v js.Value
		if len(args) > 0 {
			v = args[0]
		}
		ch <- promiseResult{val: v}
		return nil
	})
	catchFn = js.FuncOf(func(_ js.Value, args []js.Value) any {
		var reason js.Value
		if len(args) > 0 {
			reason = args[0]
		}
		ch <- promiseResult{err: jsPromiseError(reason)}
		return nil
	})
	if _, err := jsCallRecover(func() js.Value {
		return p.Call("then", thenFn, catchFn)
	}); err != nil {
		thenFn.Release()
		catchFn.Release()
		return js.Undefined(), err
	}

	select {
	case res := <-ch:
		thenFn.Release()
		catchFn.Release()
		return res.val, res.err
	case <-ctx.Done():
		go func() {
			<-ch
			thenFn.Release()
			catchFn.Release()
		}()
		return js.Undefined(), ctx.Err()
	}
}

func jsPromiseError(v js.Value) error {
	if v.IsUndefined() || v.IsNull() {
		return errors.New("crypto: subtle operation rejected")
	}
	if v.Type() == js.TypeObject || v.Type() == js.TypeFunction {
		name := v.Get("name")
		msg := v.Get("message")
		if msg.Type() == js.TypeString && msg.String() != "" {
			if name.Type() == js.TypeString && name.String() != "" {
				return errors.New("crypto: " + name.String() + ": " + msg.String())
			}
			return errors.New("crypto: " + msg.String())
		}
		if name.Type() == js.TypeString && name.String() != "" {
			return errors.New("crypto: " + name.String())
		}
	}
	return errors.New("crypto: " + v.String())
}

// RandomBytes returns n cryptographically secure random bytes using
// crypto.getRandomValues.
func RandomBytes(n int) ([]byte, error) {
	if n < 0 {
		return nil, ErrNegativeLength
	}
	if n == 0 {
		return []byte{}, nil
	}
	jsCrypto, err := jsCryptoObj()
	if err != nil {
		return nil, err
	}
	out := make([]byte, n)
	u8Ctor := js.Global().Get("Uint8Array")
	for off := 0; off < n; off += maxGetRandomValuesBytes {
		chunk := n - off
		if chunk > maxGetRandomValuesBytes {
			chunk = maxGetRandomValuesBytes
		}
		buf := u8Ctor.New(chunk)
		if _, err := jsCallRecover(func() js.Value {
			return jsCrypto.Call("getRandomValues", buf)
		}); err != nil {
			return nil, err
		}
		js.CopyBytesToGo(out[off:off+chunk], buf)
	}
	return out, nil
}

// RandomUUID returns a randomly generated RFC 4122 version 4 UUID string using
// crypto.randomUUID when available, or RandomBytes otherwise.
func RandomUUID() (string, error) {
	jsCrypto, err := jsCryptoObj()
	if err != nil {
		return "", err
	}
	if fnRaw, fnErr := interop.SafeGet(jsCrypto, "randomUUID"); fnErr == nil {
		if fn, ok := fnRaw.(js.Value); ok && fn.Type() == js.TypeFunction {
			val, callErr := jsCallRecover(func() js.Value {
				return jsCrypto.Call("randomUUID")
			})
			if callErr == nil && val.Type() == js.TypeString {
				return val.String(), nil
			}
		}
	}
	raw, err := RandomBytes(16)
	if err != nil {
		return "", err
	}
	var b [16]byte
	copy(b[:], raw)
	return formatUUIDv4(b), nil
}

// EncryptAESGCM encrypts plaintext with AES-GCM via Web SubtleCrypto, returning
// the ciphertext (with 16-byte authentication tag) and a freshly generated
// 12-byte random nonce.
func EncryptAESGCM(ctx context.Context, key, plaintext, aad []byte) (ciphertext, nonce []byte, err error) {
	if err := checkContext(ctx); err != nil {
		return nil, nil, err
	}
	if err := validateAESKeyLen(key); err != nil {
		return nil, nil, err
	}
	subtle, err := jsSubtleObj()
	if err != nil {
		return nil, nil, err
	}
	devhook.AssertNotInEventDispatch(ctx, "crypto.EncryptAESGCM")
	if jsutil.InEventDispatch(ctx) {
		return nil, nil, jsutil.ErrBlockingInEventHandler
	}
	nonce, err = RandomBytes(aesGCMNonceSize)
	if err != nil {
		return nil, nil, err
	}

	keyAlgo := js.Global().Get("Object").New()
	keyAlgo.Set("name", "AES-GCM")
	importPromise, err := jsCallRecover(func() js.Value {
		return subtle.Call("importKey", "raw", bytesToJS(key), keyAlgo, false, jsStringArray("encrypt"))
	})
	if err != nil {
		return nil, nil, ErrInvalidKey
	}
	cryptoKey, err := awaitPromise(ctx, importPromise)
	if err != nil {
		if errors.Is(err, jsutil.ErrBlockingInEventHandler) {
			return nil, nil, err
		}
		return nil, nil, ErrInvalidKey
	}

	encAlgo := js.Global().Get("Object").New()
	encAlgo.Set("name", "AES-GCM")
	encAlgo.Set("iv", bytesToJS(nonce))
	encAlgo.Set("tagLength", 128)
	if len(aad) > 0 {
		encAlgo.Set("additionalData", bytesToJS(aad))
	}
	encPromise, err := jsCallRecover(func() js.Value {
		return subtle.Call("encrypt", encAlgo, cryptoKey, bytesToJS(plaintext))
	})
	if err != nil {
		return nil, nil, err
	}
	ctBuf, err := awaitPromise(ctx, encPromise)
	if err != nil {
		return nil, nil, err
	}
	return arrayBufferToBytes(ctBuf), nonce, nil
}

// DecryptAESGCM authenticates and decrypts ciphertext using AES-GCM via Web
// SubtleCrypto.
func DecryptAESGCM(ctx context.Context, key, nonce, ciphertext, aad []byte) ([]byte, error) {
	if err := checkContext(ctx); err != nil {
		return nil, err
	}
	if err := validateAESKeyLen(key); err != nil {
		return nil, err
	}
	if len(nonce) != aesGCMNonceSize {
		return nil, ErrInvalidNonce
	}
	if len(ciphertext) < aesGCMTagSize {
		return nil, ErrDecryptFailed
	}
	subtle, err := jsSubtleObj()
	if err != nil {
		return nil, err
	}
	devhook.AssertNotInEventDispatch(ctx, "crypto.DecryptAESGCM")
	if jsutil.InEventDispatch(ctx) {
		return nil, jsutil.ErrBlockingInEventHandler
	}

	keyAlgo := js.Global().Get("Object").New()
	keyAlgo.Set("name", "AES-GCM")
	importPromise, err := jsCallRecover(func() js.Value {
		return subtle.Call("importKey", "raw", bytesToJS(key), keyAlgo, false, jsStringArray("decrypt"))
	})
	if err != nil {
		return nil, ErrInvalidKey
	}
	cryptoKey, err := awaitPromise(ctx, importPromise)
	if err != nil {
		if errors.Is(err, jsutil.ErrBlockingInEventHandler) {
			return nil, err
		}
		return nil, ErrInvalidKey
	}

	decAlgo := js.Global().Get("Object").New()
	decAlgo.Set("name", "AES-GCM")
	decAlgo.Set("iv", bytesToJS(nonce))
	decAlgo.Set("tagLength", 128)
	if len(aad) > 0 {
		decAlgo.Set("additionalData", bytesToJS(aad))
	}
	decPromise, err := jsCallRecover(func() js.Value {
		return subtle.Call("decrypt", decAlgo, cryptoKey, bytesToJS(ciphertext))
	})
	if err != nil {
		return nil, ErrDecryptFailed
	}
	ptBuf, err := awaitPromise(ctx, decPromise)
	if err != nil {
		if errors.Is(err, jsutil.ErrBlockingInEventHandler) {
			return nil, err
		}
		if ctx != nil && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, ErrDecryptFailed
	}
	return arrayBufferToBytes(ptBuf), nil
}

// GenerateECDSAKeyPair generates an ECDSA P-256 key pair via Web SubtleCrypto
// and exports PublicKey as SPKI DER and PrivateKey as PKCS#8 DER.
func GenerateECDSAKeyPair(ctx context.Context) (*ECDSAKeyPair, error) {
	if err := checkContext(ctx); err != nil {
		return nil, err
	}
	subtle, err := jsSubtleObj()
	if err != nil {
		return nil, err
	}
	devhook.AssertNotInEventDispatch(ctx, "crypto.GenerateECDSAKeyPair")
	if jsutil.InEventDispatch(ctx) {
		return nil, jsutil.ErrBlockingInEventHandler
	}

	algo := js.Global().Get("Object").New()
	algo.Set("name", "ECDSA")
	algo.Set("namedCurve", "P-256")
	genPromise, err := jsCallRecover(func() js.Value {
		return subtle.Call("generateKey", algo, true, jsStringArray("sign", "verify"))
	})
	if err != nil {
		return nil, err
	}
	pair, err := awaitPromise(ctx, genPromise)
	if err != nil {
		return nil, err
	}

	pubExportPromise, err := jsCallRecover(func() js.Value {
		return subtle.Call("exportKey", "spki", pair.Get("publicKey"))
	})
	if err != nil {
		return nil, err
	}
	pubBuf, err := awaitPromise(ctx, pubExportPromise)
	if err != nil {
		return nil, err
	}

	privExportPromise, err := jsCallRecover(func() js.Value {
		return subtle.Call("exportKey", "pkcs8", pair.Get("privateKey"))
	})
	if err != nil {
		return nil, err
	}
	privBuf, err := awaitPromise(ctx, privExportPromise)
	if err != nil {
		return nil, err
	}

	return &ECDSAKeyPair{
		PublicKey:  arrayBufferToBytes(pubBuf),
		PrivateKey: arrayBufferToBytes(privBuf),
	}, nil
}

// SignECDSA signs data using ECDSA P-256 with SHA-256 via Web SubtleCrypto.
func SignECDSA(ctx context.Context, privateKey, data []byte) ([]byte, error) {
	if err := checkContext(ctx); err != nil {
		return nil, err
	}
	if len(privateKey) == 0 {
		return nil, ErrInvalidKey
	}
	subtle, err := jsSubtleObj()
	if err != nil {
		return nil, err
	}
	devhook.AssertNotInEventDispatch(ctx, "crypto.SignECDSA")
	if jsutil.InEventDispatch(ctx) {
		return nil, jsutil.ErrBlockingInEventHandler
	}

	keyAlgo := js.Global().Get("Object").New()
	keyAlgo.Set("name", "ECDSA")
	keyAlgo.Set("namedCurve", "P-256")
	importPromise, err := jsCallRecover(func() js.Value {
		return subtle.Call("importKey", "pkcs8", bytesToJS(privateKey), keyAlgo, false, jsStringArray("sign"))
	})
	if err != nil {
		return nil, ErrInvalidKey
	}
	cryptoKey, err := awaitPromise(ctx, importPromise)
	if err != nil {
		if errors.Is(err, jsutil.ErrBlockingInEventHandler) {
			return nil, err
		}
		if ctx != nil && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, ErrInvalidKey
	}

	signAlgo := js.Global().Get("Object").New()
	signAlgo.Set("name", "ECDSA")
	signAlgo.Set("hash", "SHA-256")
	signPromise, err := jsCallRecover(func() js.Value {
		return subtle.Call("sign", signAlgo, cryptoKey, bytesToJS(data))
	})
	if err != nil {
		return nil, err
	}
	sigBuf, err := awaitPromise(ctx, signPromise)
	if err != nil {
		return nil, err
	}
	return arrayBufferToBytes(sigBuf), nil
}

// VerifyECDSA verifies an ECDSA P-256 SHA-256 signature via Web SubtleCrypto.
func VerifyECDSA(ctx context.Context, publicKey, data, sig []byte) (bool, error) {
	if err := checkContext(ctx); err != nil {
		return false, err
	}
	if len(publicKey) == 0 {
		return false, ErrInvalidKey
	}
	subtle, err := jsSubtleObj()
	if err != nil {
		return false, err
	}
	devhook.AssertNotInEventDispatch(ctx, "crypto.VerifyECDSA")
	if jsutil.InEventDispatch(ctx) {
		return false, jsutil.ErrBlockingInEventHandler
	}

	keyAlgo := js.Global().Get("Object").New()
	keyAlgo.Set("name", "ECDSA")
	keyAlgo.Set("namedCurve", "P-256")
	importPromise, err := jsCallRecover(func() js.Value {
		return subtle.Call("importKey", "spki", bytesToJS(publicKey), keyAlgo, false, jsStringArray("verify"))
	})
	if err != nil {
		return false, ErrInvalidKey
	}
	cryptoKey, err := awaitPromise(ctx, importPromise)
	if err != nil {
		if errors.Is(err, jsutil.ErrBlockingInEventHandler) {
			return false, err
		}
		if ctx != nil && ctx.Err() != nil {
			return false, ctx.Err()
		}
		return false, ErrInvalidKey
	}
	if len(sig) != ecdsaP256SigSize {
		return false, nil
	}

	verifyAlgo := js.Global().Get("Object").New()
	verifyAlgo.Set("name", "ECDSA")
	verifyAlgo.Set("hash", "SHA-256")
	verifyPromise, err := jsCallRecover(func() js.Value {
		return subtle.Call("verify", verifyAlgo, cryptoKey, bytesToJS(sig), bytesToJS(data))
	})
	if err != nil {
		return false, err
	}
	res, err := awaitPromise(ctx, verifyPromise)
	if err != nil {
		return false, err
	}
	return res.Bool(), nil
}

// DeriveKeyPBKDF2 derives keyLen bytes from password and salt using Web
// SubtleCrypto PBKDF2 with HMAC-SHA256. Rejects iterations < 1000 or keyLen <= 0.
func DeriveKeyPBKDF2(ctx context.Context, password, salt []byte, iterations, keyLen int) ([]byte, error) {
	if err := checkContext(ctx); err != nil {
		return nil, err
	}
	if iterations < minPBKDF2Iters || keyLen <= 0 {
		return nil, ErrInvalidParam
	}
	subtle, err := jsSubtleObj()
	if err != nil {
		return nil, err
	}
	devhook.AssertNotInEventDispatch(ctx, "crypto.DeriveKeyPBKDF2")
	if jsutil.InEventDispatch(ctx) {
		return nil, jsutil.ErrBlockingInEventHandler
	}

	importPromise, err := jsCallRecover(func() js.Value {
		return subtle.Call("importKey", "raw", bytesToJS(password), "PBKDF2", false, jsStringArray("deriveBits"))
	})
	if err != nil {
		return nil, err
	}
	baseKey, err := awaitPromise(ctx, importPromise)
	if err != nil {
		return nil, err
	}

	deriveAlgo := js.Global().Get("Object").New()
	deriveAlgo.Set("name", "PBKDF2")
	deriveAlgo.Set("hash", "SHA-256")
	deriveAlgo.Set("salt", bytesToJS(salt))
	deriveAlgo.Set("iterations", iterations)
	bitsPromise, err := jsCallRecover(func() js.Value {
		return subtle.Call("deriveBits", deriveAlgo, baseKey, keyLen*8)
	})
	if err != nil {
		return nil, err
	}
	bitsBuf, err := awaitPromise(ctx, bitsPromise)
	if err != nil {
		return nil, err
	}
	return arrayBufferToBytes(bitsBuf), nil
}

// DeriveKeyHKDF derives keyLen bytes from secret, salt, and info using Web
// SubtleCrypto HKDF with HMAC-SHA256.
func DeriveKeyHKDF(ctx context.Context, secret, salt, info []byte, keyLen int) ([]byte, error) {
	if err := checkContext(ctx); err != nil {
		return nil, err
	}
	if keyLen <= 0 || keyLen > maxHKDFSHA256Bytes {
		return nil, ErrInvalidParam
	}
	subtle, err := jsSubtleObj()
	if err != nil {
		return nil, err
	}
	devhook.AssertNotInEventDispatch(ctx, "crypto.DeriveKeyHKDF")
	if jsutil.InEventDispatch(ctx) {
		return nil, jsutil.ErrBlockingInEventHandler
	}

	importPromise, err := jsCallRecover(func() js.Value {
		return subtle.Call("importKey", "raw", bytesToJS(secret), "HKDF", false, jsStringArray("deriveBits"))
	})
	if err != nil {
		return nil, err
	}
	baseKey, err := awaitPromise(ctx, importPromise)
	if err != nil {
		return nil, err
	}

	deriveAlgo := js.Global().Get("Object").New()
	deriveAlgo.Set("name", "HKDF")
	deriveAlgo.Set("hash", "SHA-256")
	deriveAlgo.Set("salt", bytesToJS(salt))
	deriveAlgo.Set("info", bytesToJS(info))
	bitsPromise, err := jsCallRecover(func() js.Value {
		return subtle.Call("deriveBits", deriveAlgo, baseKey, keyLen*8)
	})
	if err != nil {
		return nil, err
	}
	bitsBuf, err := awaitPromise(ctx, bitsPromise)
	if err != nil {
		return nil, err
	}
	return arrayBufferToBytes(bitsBuf), nil
}
