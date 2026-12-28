package controller

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNormalizeOptionValue(t *testing.T) {
	tests := []struct {
		name string
		in   any
		want string
	}{
		{name: "string stays as is", in: "hello", want: "hello"},
		{name: "bool", in: true, want: "true"},
		{name: "int", in: 443, want: "443"},
		{name: "float64 integer", in: float64(8000), want: "8000"},
		{name: "nil becomes empty", in: nil, want: ""},
		{name: "number array serialized as json", in: []any{float64(80), float64(443)}, want: `[80,443]`},
		{name: "string array serialized as json", in: []any{"80", "443"}, want: `["80","443"]`},
		{name: "object serialized as json", in: map[string]any{"enabled": true}, want: `{"enabled":true}`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, normalizeOptionValue(tt.in))
		})
	}
}
