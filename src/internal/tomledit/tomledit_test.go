package tomledit

import (
	"reflect"
	"testing"
)

func TestParseInlineTable_TrailingComments(t *testing.T) {
	kv, keys, ok := ParseInlineTable(`{ API_KEY = "$API_KEY", HASH = "a#b" } # end-of-line comment`)
	if !ok {
		t.Fatal("expected ParseInlineTable to accept trailing # comment")
	}
	if !reflect.DeepEqual(keys, []string{"API_KEY", "HASH"}) {
		t.Errorf("keys = %v", keys)
	}
	if kv["API_KEY"] != "$API_KEY" || kv["HASH"] != "a#b" {
		t.Errorf("kv = %+v", kv)
	}
	if _, _, ok := ParseInlineTable(`{ A = "1" } garbage # comment`); ok {
		t.Error("expected ParseInlineTable to reject trailing garbage before comment")
	}
}

func TestParseTableHeaderParts_AndFormatKey(t *testing.T) {
	parts, isArr, ok := ParseTableHeaderParts(`[mcp_servers."my.srv".env] # comment`)
	if !ok || isArr || !reflect.DeepEqual(parts, []string{"mcp_servers", "my.srv", "env"}) {
		t.Errorf("got (%v, %v, %v)", parts, isArr, ok)
	}
	if FormatKey("linear") != "linear" || FormatKey("my.srv") != `"my.srv"` {
		t.Errorf("FormatKey mismatch")
	}
}
