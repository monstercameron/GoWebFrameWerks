package app

var (
	validTagByte = func() [256]uint8 {
		var t [256]uint8
		for c := 'a'; c <= 'z'; c++ {
			t[c] = 3
		}
		for c := 'A'; c <= 'Z'; c++ {
			t[c] = 3
		}
		for c := '0'; c <= '9'; c++ {
			t[c] = 1
		}
		t['-'] = 1
		return t
	}()

	validAttrByte = func() [256]uint8 {
		var t [256]uint8
		for c := 'a'; c <= 'z'; c++ {
			t[c] = 3
		}
		for c := 'A'; c <= 'Z'; c++ {
			t[c] = 3
		}
		for c := '0'; c <= '9'; c++ {
			t[c] = 1
		}
		t['_'] = 3
		t[':'] = 3
		t['.'] = 1
		t['-'] = 1
		return t
	}()
)
