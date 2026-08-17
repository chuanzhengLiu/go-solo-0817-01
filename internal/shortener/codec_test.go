package shortener

import (
	"errors"
	"math"
	"testing"
)

func pow62(n int) int64 {
	v := int64(1)
	for i := 0; i < n; i++ {
		v *= 62
	}
	return v
}

func TestEncodeDecodeRoundTrip(t *testing.T) {
	values := []int64{
		0, 1, 61, 62, 63,
		pow62(2) - 1, pow62(2),
		pow62(6) - 1, pow62(6),
		math.MaxInt64,
	}
	for _, v := range values {
		code := EncodeBase62(v)
		got, err := DecodeBase62(code)
		if err != nil {
			t.Fatalf("DecodeBase62(EncodeBase62(%d)=%q) error: %v", v, code, err)
		}
		if got != v {
			t.Errorf("round trip %d -> %q -> %d", v, code, got)
		}
	}
}

func TestEncodeKnownValues(t *testing.T) {
	cases := map[int64]string{
		0:  "0",
		1:  "1",
		10: "A",
		61: "z",
		62: "10",
	}
	for v, want := range cases {
		if got := EncodeBase62(v); got != want {
			t.Errorf("EncodeBase62(%d) = %q, want %q", v, got, want)
		}
	}
}

func TestPadLeft(t *testing.T) {
	if got := PadLeft(EncodeBase62(1), 6); got != "000001" {
		t.Errorf("PadLeft(1, 6) = %q, want %q", got, "000001")
	}
	if got := PadLeft("abcdef", 6); got != "abcdef" {
		t.Errorf("PadLeft already at minLen = %q", got)
	}
	if got := PadLeft("abcdefg", 6); got != "abcdefg" {
		t.Errorf("PadLeft longer than minLen = %q", got)
	}
}

func TestDecodeInvalid(t *testing.T) {
	for _, code := range []string{"", "a-b", "a b", "a/b", "\xe7\x9f\xad"} {
		if _, err := DecodeBase62(code); !errors.Is(err, ErrInvalidChar) {
			t.Errorf("DecodeBase62(%q) err = %v, want ErrInvalidChar", code, err)
		}
	}
}

func TestGeneratorSequence(t *testing.T) {
	g := NewGenerator(6)
	if got := g.Next(); got != "000001" {
		t.Errorf("first code = %q, want %q", got, "000001")
	}
	if got := g.Next(); got != "000002" {
		t.Errorf("second code = %q, want %q", got, "000002")
	}
	g.FastForward(100)
	want := PadLeft(EncodeBase62(101), 6)
	if got := g.Next(); got != want {
		t.Errorf("after FastForward(100), next = %q, want %q", got, want)
	}
	// FastForward 不允许回退计数器
	g.FastForward(10)
	if got := g.Next(); got != PadLeft(EncodeBase62(102), 6) {
		t.Errorf("FastForward must not rewind, next = %q", got)
	}
}
