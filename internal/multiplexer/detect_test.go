package multiplexer

import (
	"errors"
	"testing"
)

// TestDetectKeysOnRuntimeEnvironment covers runtime backend selection, not
// which multiplexer binaries happen to be installed.
func TestDetectKeysOnRuntimeEnvironment(t *testing.T) {
	cases := []struct {
		name     string
		tmux     string
		herdrEnv string
		rexBlock string
		want     string
	}{
		{"TMUX only selects tmux", "/tmp/tmux-1/default,1,0", "", "", "tmux"},
		{"HERDR_ENV=1 only selects herdr", "", "1", "", "herdr"},
		{"REX_BLOCK only selects rex", "", "", "block:11111111-1111-1111-1111-111111111111", "rex"},
		{"all present selects tmux", "/tmp/tmux-1/default,1,0", "1", "block:11111111-1111-1111-1111-111111111111", "tmux"},
		{"herdr takes precedence over rex", "", "1", "block:11111111-1111-1111-1111-111111111111", "herdr"},
		{"no pane signal returns no-multiplexer error", "", "", "", "none"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("TMUX", tc.tmux)
			t.Setenv("HERDR_ENV", tc.herdrEnv)
			t.Setenv("REX_BLOCK", tc.rexBlock)

			mux, err := Detect()
			if tc.want == "none" {
				if !errors.Is(err, ErrNoMultiplexer) || mux != nil {
					t.Fatalf("Detect() = (%T, %v), want (nil, ErrNoMultiplexer)", mux, err)
				}
			} else if err != nil || NameOf(mux) != tc.want {
				t.Fatalf("Detect() = (%T, %v), want backend %s", mux, err, tc.want)
			}
		})
	}
}
