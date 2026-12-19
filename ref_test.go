package openapi2jsonschema

import "testing"

func TestEscapeJSONPointer(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"a/b", "a~1b"},
		{"a~b", "a~0b"},
		{"~/", "~0~1"},
		{"~1", "~01"},
		{"Pet", "Pet"},
	}

	for _, tt := range tests {
		got := escapeJSONPointer(tt.input)
		if got != tt.want {
			t.Errorf("escapeJSONPointer(%q) = %q, want %q", tt.input, got, tt.want)
		}
	}
}

func TestRewriteRef(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"#/components/schemas/Pet", "#/$defs/Pet"},
		{"#/components/schemas/io.k8s.api.core.v1.Pod", "#/$defs/io.k8s.api.core.v1.Pod"},
		{"#/components/schemas/Foo.Bar", "#/$defs/Foo.Bar"},
		{"#/some/other/path", "#/some/other/path"},
		{"", ""},
	}

	for _, tt := range tests {
		got := rewriteRef(tt.input)
		if got != tt.want {
			t.Errorf("rewriteRef(%q) = %q, want %q", tt.input, got, tt.want)
		}
	}
}
