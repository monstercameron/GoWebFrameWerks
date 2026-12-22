//go:build js && wasm

package auth

import "syscall/js"

// prfValuesToJS builds an AuthenticationExtensionsPRFValues dictionary.
func prfValuesToJS(objCtor js.Value, p PasskeyPRF) (js.Value, error) {
	first, err := bytesToJS(p.First)
	if err != nil {
		return js.Undefined(), err
	}
	second := js.Undefined()
	if len(p.Second) > 0 {
		if second, err = bytesToJS(p.Second); err != nil {
			return js.Undefined(), err
		}
	}
	return jsCallRecover(func() js.Value {
		values := objCtor.New()
		values.Set("first", first)
		if !second.IsUndefined() {
			values.Set("second", second)
		}
		return values
	})
}

// prfExtensionToJS builds the extensions member of the ceremony options, or
// returns undefined when no PRF is asked for. An inputs value without First
// asks only whether the authenticator has a PRF.
func prfExtensionToJS(objCtor js.Value, eval *PasskeyPRF, byCredential map[string]PasskeyPRF) (js.Value, error) {
	if eval == nil && len(byCredential) == 0 {
		return js.Undefined(), nil
	}
	evalJS := js.Undefined()
	var err error
	if eval != nil && len(eval.First) > 0 {
		if evalJS, err = prfValuesToJS(objCtor, *eval); err != nil {
			return js.Undefined(), err
		}
	}
	byCredentialJS := make(map[string]js.Value, len(byCredential))
	for id, inputs := range byCredential {
		if byCredentialJS[id], err = prfValuesToJS(objCtor, inputs); err != nil {
			return js.Undefined(), err
		}
	}
	return jsCallRecover(func() js.Value {
		prf := objCtor.New()
		if !evalJS.IsUndefined() {
			prf.Set("eval", evalJS)
		}
		if len(byCredentialJS) > 0 {
			record := objCtor.New()
			for id, values := range byCredentialJS {
				record.Set(id, values)
			}
			prf.Set("evalByCredential", record)
		}
		extensions := objCtor.New()
		extensions.Set("prf", prf)
		return extensions
	})
}

// readPRFOutputs reads the prf member of cred.getClientExtensionResults().
// Browsers that do not know the extension leave it out, which reads as "no
// PRF". It never returns an error, because the passkey itself is good.
func readPRFOutputs(cred js.Value) (enabled bool, results *PasskeyPRF) {
	fn, ok := safeGetJS(cred, "getClientExtensionResults")
	if !ok || fn.Type() != js.TypeFunction {
		return false, nil
	}
	outputs, err := jsCallRecover(func() js.Value { return cred.Call("getClientExtensionResults") })
	if err != nil {
		return false, nil
	}
	prf, ok := safeGetJS(outputs, "prf")
	if !ok {
		return false, nil
	}
	if v, ok := safeGetJS(prf, "enabled"); ok && v.Type() == js.TypeBoolean {
		enabled = v.Bool()
	}
	values, ok := safeGetJS(prf, "results")
	if !ok {
		return enabled, nil
	}
	first := readPRFResult(values, "first")
	if first == nil {
		return enabled, nil
	}
	return true, &PasskeyPRF{First: first, Second: readPRFResult(values, "second"), result: true}
}

func readPRFResult(values js.Value, name string) []byte {
	v, ok := safeGetJS(values, name)
	if !ok || v.Type() != js.TypeObject {
		return nil
	}
	if b := arrayBufferToBytes(v); len(b) == passkeyPRFResultBytes {
		return b
	}
	return nil
}
