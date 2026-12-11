package cmd

import (
	"errors"
	"strings"
	"testing"
)

func TestReadMessage_SizeLimit(t *testing.T) {
	orig := maxMessageSize
	maxMessageSize = 100
	t.Cleanup(func() { maxMessageSize = orig })

	tests := []struct {
		size    int
		wantErr bool
	}{
		{0, false},
		{99, false},
		{100, false}, // exactly the limit is allowed
		{101, true},
		{10000, true},
	}

	for _, tc := range tests {
		body, err := readMessage(strings.NewReader(strings.Repeat("x", tc.size)))
		if tc.wantErr {
			if !errors.Is(err, errMessageTooLarge) {
				t.Errorf("size %d: expected errMessageTooLarge, got %v", tc.size, err)
			}
			continue
		}
		if err != nil {
			t.Errorf("size %d: unexpected error: %v", tc.size, err)
		}
		if len(body) != tc.size {
			t.Errorf("size %d: expected %d bytes, got %d", tc.size, tc.size, len(body))
		}
	}
}
