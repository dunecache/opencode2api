package jsonutil

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestMarshal(t *testing.T) {
	tests := []struct {
		name  string
		value any
		want  string
	}{
		{"html characters are not escaped", map[string]string{"text": "<>&"}, `{"text":"<>&"}`},
		{"newline is trimmed", map[string]int{"a": 1}, `{"a":1}`},
		{"nested value", map[string]any{"a": []any{1, true, nil}}, `{"a":[1,true,null]}`},
		{"string", "hello", `"hello"`},
		{"nil", nil, "null"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := Marshal(test.value)
			if err != nil {
				t.Fatalf("Marshal error: %v", err)
			}
			if string(got) != test.want {
				t.Fatalf("Marshal = %q, want %q", got, test.want)
			}
		})
	}

	if _, err := Marshal(make(chan int)); err == nil {
		t.Error("Marshal of a channel did not fail")
	}
}

func TestMarshalMapOrder(t *testing.T) {
	got, err := Marshal(map[string]int{"z": 1, "a": 2, "m": 3})
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != `{"a":2,"m":3,"z":1}` {
		t.Errorf("map order = %s", got)
	}
}

func TestEnsureEOF(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		wantErr string
	}{
		{"single value", `{"a":1}`, ""},
		{"trailing whitespace", `{"a":1}  ` + "\n\t", ""},
		{"multiple values", `{"a":1}{"b":2}`, "multiple JSON values"},
		{"trailing garbage", `{"a":1}x`, "invalid character"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dec := json.NewDecoder(strings.NewReader(test.input))
			var value any
			if err := dec.Decode(&value); err != nil {
				t.Fatalf("initial Decode: %v", err)
			}
			err := EnsureEOF(dec)
			if test.wantErr == "" {
				if err != nil {
					t.Fatalf("EnsureEOF = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), test.wantErr) {
				t.Fatalf("EnsureEOF = %v, want %q", err, test.wantErr)
			}
		})
	}
}

func TestFirstNonZero(t *testing.T) {
	tests := []struct {
		values []int
		want   int
	}{
		{nil, 0},
		{[]int{0, 0, 0}, 0},
		{[]int{0, 7, 9}, 7},
		{[]int{-1, 5}, -1},
	}
	for _, test := range tests {
		if got := FirstNonZero(test.values...); got != test.want {
			t.Errorf("FirstNonZero(%v) = %d, want %d", test.values, got, test.want)
		}
	}
}

func TestParseJSONOrString(t *testing.T) {
	tests := []struct {
		name  string
		input string
		check func(t *testing.T, got any)
	}{
		{"empty becomes object", "", func(t *testing.T, got any) {
			object, ok := got.(map[string]any)
			if !ok || len(object) != 0 {
				t.Fatalf("got %#v, want empty object", got)
			}
		}},
		{"object", `{"a":1}`, func(t *testing.T, got any) {
			if IntAt(got.(map[string]any), "a") != 1 {
				t.Fatalf("got %#v", got)
			}
		}},
		{"number", `123`, func(t *testing.T, got any) {
			if got != float64(123) {
				t.Fatalf("got %#v (%T)", got, got)
			}
		}},
		{"boolean", `true`, func(t *testing.T, got any) {
			if got != true {
				t.Fatalf("got %#v", got)
			}
		}},
		{"quoted string", `"quoted"`, func(t *testing.T, got any) {
			if got != "quoted" {
				t.Fatalf("got %#v", got)
			}
		}},
		{"invalid stays string", `not json`, func(t *testing.T, got any) {
			if got != "not json" {
				t.Fatalf("got %#v", got)
			}
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			test.check(t, ParseJSONOrString(test.input))
		})
	}
}

func TestPut(t *testing.T) {
	object := map[string]any{"keep": 1}
	Put(object, "set", "value")
	Put(object, "nil", nil)
	if object["set"] != "value" {
		t.Errorf("Put did not set value: %#v", object)
	}
	if _, ok := object["nil"]; ok {
		t.Errorf("Put set a nil value: %#v", object)
	}
	if object["keep"] != 1 {
		t.Errorf("Put disturbed existing key: %#v", object)
	}
}

func TestFirstAny(t *testing.T) {
	tests := []struct {
		values []any
		want   any
	}{
		{nil, nil},
		{[]any{nil, nil}, nil},
		{[]any{nil, 0, "x"}, 0},
		{[]any{false, "x"}, false},
	}
	for _, test := range tests {
		if got := FirstAny(test.values...); got != test.want {
			t.Errorf("FirstAny(%v) = %#v, want %#v", test.values, got, test.want)
		}
	}
}

func TestCloneMap(t *testing.T) {
	if CloneMap(nil) != nil {
		t.Error("CloneMap(nil) is not nil")
	}

	original := map[string]any{
		"nested": map[string]any{"list": []any{map[string]any{"value": "a"}}},
		"scalar": "shared",
	}
	clone := CloneMap(original)
	if len(clone) != len(original) {
		t.Fatalf("clone length = %d", len(clone))
	}

	clone["nested"].(map[string]any)["list"].([]any)[0].(map[string]any)["value"] = "b"
	if got := AnyAt(original, "nested", "list").([]any)[0].(map[string]any)["value"]; got != "a" {
		t.Errorf("clone mutated original: %#v", got)
	}
	if clone["scalar"] != original["scalar"] {
		t.Error("scalar was not shared")
	}
}

func TestAsSlice(t *testing.T) {
	if got := AsSlice(nil); got != nil {
		t.Errorf("AsSlice(nil) = %#v", got)
	}
	original := []any{1, 2}
	if got := AsSlice(original); len(got) != 2 || got[0] != 1 {
		t.Errorf("AsSlice(slice) = %#v", got)
	}
	got := AsSlice("one")
	if len(got) != 1 || got[0] != "one" {
		t.Errorf("AsSlice(scalar) = %#v", got)
	}
}

func TestPathAccessors(t *testing.T) {
	object := map[string]any{
		"string": "value",
		"bool":   true,
		"int":    42,
		"float":  3.9,
		"number": json.Number("17"),
		"badnum": json.Number("nope"),
		"list":   []any{"a", "b"},
		"map":    map[string]any{"inner": "deep"},
		"nested": map[string]any{"list": []any{1}},
	}

	if got := StringAt(object, "string"); got != "value" {
		t.Errorf("StringAt = %q", got)
	}
	if got := StringAt(object, "missing"); got != "" {
		t.Errorf("StringAt missing = %q", got)
	}
	if got := StringAt(object, "int"); got != "" {
		t.Errorf("StringAt non-string = %q", got)
	}
	if !BoolAt(object, "bool") {
		t.Error("BoolAt = false")
	}
	if BoolAt(object, "missing") {
		t.Error("BoolAt missing = true")
	}
	if got := IntAt(object, "int"); got != 42 {
		t.Errorf("IntAt int = %d", got)
	}
	if got := IntAt(object, "float"); got != 3 {
		t.Errorf("IntAt float = %d, want truncated 3", got)
	}
	if got := IntAt(object, "number"); got != 17 {
		t.Errorf("IntAt json.Number = %d", got)
	}
	if got := IntAt(object, "badnum"); got != 0 {
		t.Errorf("IntAt bad json.Number = %d", got)
	}
	if got := IntAt(object, "string"); got != 0 {
		t.Errorf("IntAt string = %d", got)
	}
	if got := Int64At(object, "int"); got != 42 {
		t.Errorf("Int64At = %d", got)
	}
	if got := SliceAt(object, "list"); len(got) != 2 {
		t.Errorf("SliceAt = %#v", got)
	}
	if got := SliceAt(object, "string"); got != nil {
		t.Errorf("SliceAt non-slice = %#v", got)
	}
	if got := SliceAt(object, "nested", "list"); len(got) != 1 {
		t.Errorf("SliceAt nested = %#v", got)
	}
	if got := MapAt(object, "map"); got["inner"] != "deep" {
		t.Errorf("MapAt = %#v", got)
	}
	if got := MapAt(object, "list"); got != nil {
		t.Errorf("MapAt non-map = %#v", got)
	}
	if got := AnyAt(object); got == nil {
		t.Error("AnyAt with empty path = nil")
	}
	if got := AnyAt(object, "missing", "deeper"); got != nil {
		t.Errorf("AnyAt missing = %#v", got)
	}
	if got := AnyAt(object, "string", "deeper"); got != nil {
		t.Errorf("AnyAt through non-map = %#v", got)
	}
}

func TestFirstString(t *testing.T) {
	tests := []struct {
		values []string
		want   string
	}{
		{nil, ""},
		{[]string{"", "   ", "\t"}, ""},
		{[]string{"  first  ", "second"}, "first"},
		{[]string{"", "  ", "third"}, "third"},
	}
	for _, test := range tests {
		if got := FirstString(test.values...); got != test.want {
			t.Errorf("FirstString(%q) = %q, want %q", test.values, got, test.want)
		}
	}
}
