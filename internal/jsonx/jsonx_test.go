package jsonx

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRoundTripKeepsKeyOrderAndFormat(t *testing.T) {
	in := `{
    "zeta": 1,
    "alpha": {
        "b": [],
        "a": {}
    },
    "list": [
        "x/y",
        "naïve <tag> & more",
        true,
        null,
        1.5
    ]
}`
	v, err := Decode([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	out, err := Pretty(v)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != in {
		t.Errorf("round trip changed the document\n--- got\n%s\n--- want\n%s", out, in)
	}
}

func TestObjectEditing(t *testing.T) {
	obj, err := DecodeObject([]byte(`{"a":1,"b":"two","c":true}`))
	if err != nil {
		t.Fatal(err)
	}
	obj.Set("b", "changed").Set("d", []any{}).Delete("a")
	got, _ := Compact(obj)
	if string(got) != `{"b":"changed","c":true,"d":[]}` {
		t.Errorf("Compact = %s", got)
	}
	if obj.String("b") != "changed" || !obj.Bool("c") || obj.Array("d") == nil || obj.Object("missing") != nil {
		t.Error("typed getters mismatch")
	}
	if strings.Join(obj.Keys(), ",") != "b,c,d" {
		t.Errorf("Keys = %v", obj.Keys())
	}
}

func TestEscaping(t *testing.T) {
	got, _ := Compact("quote\" back\\ nl\n ctl\x01 slash/ é")
	want := `"quote\" back\\ nl\n ctl\u0001 slash/ é"`
	if string(got) != want {
		t.Errorf("escape = %s, want %s", got, want)
	}
	var back string
	if err := json.Unmarshal(got, &back); err != nil || back != "quote\" back\\ nl\n ctl\x01 slash/ é" {
		t.Errorf("not valid JSON or lossy: %v %q", err, back)
	}
}

func TestDecodeErrors(t *testing.T) {
	for _, bad := range []string{``, `{`, `{"a":1} x`, `[1,]`} {
		if _, err := Decode([]byte(bad)); err == nil {
			t.Errorf("Decode(%q) should fail", bad)
		}
	}
	if _, err := DecodeObject([]byte(`[1]`)); err == nil {
		t.Error("DecodeObject of an array should fail")
	}
}
