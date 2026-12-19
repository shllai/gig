package jsonedit

import (
	"testing"
)

func TestRoundTripAndCanonical(t *testing.T) {
	in := "{\n  \"a\": \"x && y\",\n  \"n\": 30\n}\n"
	root, err := ParseEmptyObject(in)
	if err != nil {
		t.Fatal(err)
	}
	out, err := Encode(root, DetectIndent([]byte(in)), true, 4096)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != in {
		t.Errorf("got %q, want %q", string(out), in)
	}
	reordered, err := ParseEmptyObject(`{"n": 30, "a": "x && y"}`)
	if err != nil {
		t.Fatal(err)
	}
	if Canonical(root) != Canonical(reordered) {
		t.Error("Canonical should ignore member order")
	}
}
