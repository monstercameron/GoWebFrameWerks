package validate

import "testing"

// TestParseIPv4PartBases checks each IPv4 part spelling: decimal, octal with a
// leading zero, and hexadecimal with either case of the 0x prefix and digits.
func TestParseIPv4PartBases(t *testing.T) {
	tests := []struct {
		name string
		part string
		max  uint64
		want uint64
		ok   bool
	}{
		{"decimal", "255", 255, 255, true},
		{"hex lower", "0xff", 255, 255, true},
		{"hex upper prefix and digits", "0XFF", 255, 255, true},
		{"hex mixed case", "0xAb", 255, 171, true},
		{"octal", "017", 255, 15, true},
		{"octal digit 8 is invalid", "08", 255, 0, false},
		{"hex digit past f", "0x1G", 255, 0, false},
		{"hex value above the limit", "0x100", 255, 0, false},
		{"decimal above the limit", "256", 255, 0, false},
		{"empty part", "", 255, 0, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := parseIPv4Part(tc.part, tc.max)
			if got != tc.want || ok != tc.ok {
				t.Fatalf("parseIPv4Part(%q, %d) = %d, %v; want %d, %v", tc.part, tc.max, got, ok, tc.want, tc.ok)
			}
		})
	}
}
