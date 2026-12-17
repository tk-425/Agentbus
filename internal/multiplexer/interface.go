// Package multiplexer lets the Watcher discover panes, inject Requests, and
// detect when an Agent instance is Idle across supported terminal backends.
package multiplexer

import "time"

// Pane describes a single multiplexer pane discovered on the system.
type Pane struct {
	ID      string
	CWD     string
	Command string
	// PID is the pane's top process (the shell), used to resolve an agent's
	// real command from its process subtree when Command is a retitled proctitle
	// (tmux only). Backends that identify agents by their own metadata (herdr)
	// leave this zero.
	PID int
}

// Multiplexer is the backend contract used by discovery and the Watcher.
type Multiplexer interface {
	// Inject types text into the pane (used only for Requests, only while Idle).
	Inject(paneID, text string) error
	// IsIdle reports whether the pane's agent is not mid-task.
	IsIdle(paneID string) (bool, error)
	// AwaitBusy blocks until the pane's agent leaves Idle — the signal that an
	// injected Request was actually accepted — or until timeout elapses. A
	// false return means the transition was never observed.
	AwaitBusy(paneID string, timeout time.Duration) (bool, error)
	// PressEnter sends a lone Enter keypress, used to retry Request submission
	// when the agent never left Idle after an Inject.
	PressEnter(paneID string) error
	// ListPanes enumerates the panes known to the backend.
	ListPanes() ([]Pane, error)
}
