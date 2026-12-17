package multiplexer

import (
	"errors"
	"os"
)

// ErrNoMultiplexer is returned by Detect when no supported pane is detected.
var ErrNoMultiplexer = errors.New("no supported multiplexer detected: run agentbus inside a tmux, herdr, or Rex session")

// Detect selects a backend from the pane environment, not installed binaries.
// Keep tmux and herdr ahead of Rex so an inherited REX_BLOCK does not select
// the outer pane when another multiplexer is running inside it.
func Detect() (Multiplexer, error) {
	if os.Getenv("TMUX") != "" {
		return NewTmux(), nil
	}
	if os.Getenv("HERDR_ENV") == "1" {
		return NewHerdr(), nil
	}
	if os.Getenv("REX_BLOCK") != "" {
		return NewRex(), nil
	}
	return nil, ErrNoMultiplexer
}
