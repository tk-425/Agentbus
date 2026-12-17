package multiplexer

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	rexTerminal       = "com.superlogical.terminal"
	rexCommandTimeout = 2 * time.Second
	rexStatusPoll     = 100 * time.Millisecond
)

// Rex uses the installed Rex CLI, without starting a Rex server.
type Rex struct {
	run func(ctx context.Context, input string, args ...string) ([]byte, error)
}

func NewRex() *Rex { return &Rex{run: runRex} }

// IsRexPaneID reports whether an explicit pane ID uses Rex's block namespace.
func IsRexPaneID(paneID string) bool {
	id, ok := strings.CutPrefix(paneID, "block:")
	return ok && id != ""
}

func runRex(ctx context.Context, input string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, rexCommandTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "rex", append([]string{"--autostart=false"}, args...)...)
	if input != "" {
		cmd.Stdin = strings.NewReader(input)
	}
	out, err := cmd.Output()
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	if err != nil {
		return nil, fmt.Errorf("rex %s: %w", args[0], err)
	}
	return out, nil
}

func (x *Rex) readJSON(ctx context.Context, dst any, args ...string) error {
	out, err := x.run(ctx, "", args...)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(out, dst); err != nil {
		return fmt.Errorf("parse rex %s: %w", args[0], err)
	}
	return nil
}

type rexBlock struct {
	ID      string `json:"block_id"`
	Host    string `json:"host_id"`
	Creator string `json:"creator_name"`
}

type rexProcess struct {
	PID    int    `json:"pid"`
	Name   string `json:"name"`
	CWD    string `json:"cwd"`
	Argv0  string `json:"argv0"`
	Script string `json:"script"`
}

func (p rexProcess) command() string {
	for _, name := range []string{p.Script, p.Argv0, p.Name} {
		if name != "" {
			return filepath.Base(name)
		}
	}
	return ""
}

func (x *Rex) blockJSON(ctx context.Context, paneID, method string, dst any) error {
	if !IsRexPaneID(paneID) {
		return fmt.Errorf("rex: expected a full block ID, got %q", paneID)
	}
	return x.readJSON(ctx, dst, "block", "call", "-s", paneID, "-b", paneID, method)
}

func (x *Rex) foreground(ctx context.Context, paneID string) (*rexProcess, error) {
	var info struct {
		Foreground *rexProcess `json:"foreground"`
	}
	err := x.blockJSON(ctx, paneID, "process", &info)
	return info.Foreground, err
}

// ListPanes lists local terminal blocks across Rex sessions. JSON block lists
// are scoped to one session even though the text listing supports --all.
func (x *Rex) ListPanes() ([]Pane, error) {
	ctx := context.Background()
	var server struct {
		Host string `json:"host_id"`
	}
	if err := x.readJSON(ctx, &server, "whoami", "--json"); err != nil {
		return nil, err
	}
	if server.Host == "" {
		return nil, fmt.Errorf("rex whoami: missing host ID")
	}
	var list struct {
		Sessions []struct {
			ID string `json:"session_id"`
		} `json:"sessions"`
	}
	if err := x.readJSON(ctx, &list, "ls", "--json"); err != nil {
		return nil, err
	}
	var panes []Pane
	for _, session := range list.Sessions {
		if session.ID == "" {
			continue
		}
		var blocks struct {
			Blocks []rexBlock `json:"blocks"`
		}
		if err := x.readJSON(ctx, &blocks, "block", "ls", "-s", session.ID, "--short=false", "--json"); err != nil {
			continue // a session can close during the scan
		}
		for _, block := range blocks.Blocks {
			if block.Host != server.Host || block.Creator != rexTerminal || !IsRexPaneID(block.ID) {
				continue
			}
			p, err := x.foreground(ctx, block.ID)
			if err == nil && p != nil && p.CWD != "" {
				panes = append(panes, Pane{ID: block.ID, CWD: p.CWD, Command: p.command()})
			}
		}
	}
	return panes, nil
}

type rexState uint8

const (
	rexUnknown rexState = iota
	rexIdle
	rexBusy
)

func (x *Rex) state(ctx context.Context, paneID string) (rexState, error) {
	var status struct {
		Records []struct {
			State string      `json:"state"`
			Owner *rexProcess `json:"owner"`
		} `json:"records"`
	}
	if err := x.blockJSON(ctx, paneID, "program_status", &status); err != nil {
		return rexUnknown, err
	}
	if len(status.Records) == 0 {
		return rexUnknown, nil
	}
	p, err := x.foreground(ctx, paneID)
	if err != nil || p == nil || p.PID == 0 || p.Name == "" {
		return rexUnknown, err
	}
	var ready, uncertain bool
	for _, record := range status.Records {
		// Rex retains done/error records after a process exits. Its owner
		// identity includes both PID and name, since PIDs can be reused.
		if record.Owner == nil || record.Owner.PID != p.PID || record.Owner.Name != p.Name {
			continue
		}
		switch record.State {
		case "working", "blocked":
			return rexBusy, nil
		case "idle", "done":
			ready = true
		default:
			uncertain = true
		}
	}
	if ready && !uncertain {
		return rexIdle, nil
	}
	return rexUnknown, nil
}

func (x *Rex) IsIdle(paneID string) (bool, error) {
	state, err := x.state(context.Background(), paneID)
	return state == rexIdle, err
}

// AwaitBusy also counts a blocked agent as having left Idle: do not retry
// Enter into a permission or authentication prompt.
func (x *Rex) AwaitBusy(paneID string, timeout time.Duration) (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	ticker := time.NewTicker(rexStatusPoll)
	defer ticker.Stop()
	for ctx.Err() == nil {
		state, err := x.state(ctx, paneID)
		if ctx.Err() != nil {
			break
		}
		if err != nil || state == rexBusy {
			return state == rexBusy, err
		}
		select {
		case <-ctx.Done():
		case <-ticker.C:
		}
	}
	return false, nil
}

// Inject uses Rex's paste event after the Watcher has confirmed Idle. Pass
// the JSON on stdin so message contents are not shell syntax or process args.
func (x *Rex) Inject(paneID, text string) error {
	if !IsRexPaneID(paneID) {
		return fmt.Errorf("rex: expected a full block ID, got %q", paneID)
	}
	input, err := json.Marshal(map[string]any{
		"block_id": paneID,
		"event": map[string]any{
			"type":    "paste",
			"payload": map[string]string{"text": text},
		},
	})
	if err != nil {
		return err
	}
	if _, err := x.run(context.Background(), string(input), "api", "call", "-s", paneID, "block.event", "-"); err != nil {
		return err
	}
	time.Sleep(injectSettle)
	return x.PressEnter(paneID)
}

func (x *Rex) PressEnter(paneID string) error {
	idle, err := x.IsIdle(paneID)
	if err != nil || !idle {
		return err
	}
	_, err = x.run(context.Background(), "", "send-key", "-s", paneID, "-b", paneID, "enter")
	return err
}
