package app

import (
	"encoding/json"
	"testing"
)

func FuzzStrictProtocolJSON(f *testing.F) {
	for _, raw := range []string{`{"action":"send","files":["x"]}`, `{"id":"a","id":"b"}`, `{"id":"a","ID":"b"}`, `{"x":{"a":1,"a":2}}`, `[{"x":1}]`, `{"x":1}{"x":2}`, `{"x":"\ud800"}`, `null`, `{"payload":[1,2,3]}`} {
		f.Add([]byte(raw))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		if len(raw) > 128<<10 {
			t.Skip()
		}
		var got any
		if e := decodeStrict(raw, &got, false); e != nil {
			return
		}
		if !json.Valid(raw) {
			t.Fatal("accepted non-JSON")
		}
		tail := append(append([]byte(nil), raw...), []byte(" {}")...)
		if e := decodeStrict(tail, &got, false); e == nil {
			t.Fatal("accepted trailing JSON")
		}
	})
}
func TestStrictProtocolCaseAlias(t *testing.T) {
	var dst struct {
		ID string `json:"id"`
	}
	if e := decodeStrict([]byte(`{"id":"a","ID":"b"}`), &dst, true); e == nil {
		t.Fatal("case aliases interpreted differently")
	}
}
