package multiplexer

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

const rexTestPane = "block:11111111-1111-1111-1111-111111111111"
const rexTestForeground = `{"foreground":{"pid":42,"name":"node","argv0":"pi","cwd":"/project"}}`

func TestRexDiscoversLocalTerminalPanesAcrossSessions(t *testing.T) {
	const second = "block:22222222-2222-2222-2222-222222222222"
	replies := map[string]string{
		"whoami --json": `{"host_id":"local"}`,
		"ls --json":     `{"sessions":[{"session_id":"session:a"},{"session_id":"session:gone"},{"session_id":"session:b"}]}`,
		"block ls -s session:a --short=false --json": `{"blocks":[
			{"block_id":"` + rexTestPane + `","host_id":"local","creator_name":"com.superlogical.terminal"},
			{"block_id":"block:remote","host_id":"other","creator_name":"com.superlogical.terminal"},
			{"block_id":"block:editor","host_id":"local","creator_name":"com.superlogical.editor"}]}`,
		"block ls -s session:b --short=false --json":                       `{"blocks":[{"block_id":"` + second + `","host_id":"local","creator_name":"com.superlogical.terminal"}]}`,
		"block call -s " + rexTestPane + " -b " + rexTestPane + " process": rexTestForeground,
		"block call -s " + second + " -b " + second + " process":           `{"foreground":{"pid":71,"name":"python","argv0":"python","script":"/path with spaces/claude","cwd":"/project/sub"}}`,
	}
	x := &Rex{run: func(_ context.Context, _ string, args ...string) ([]byte, error) {
		key := strings.Join(args, " ")
		if key == "block ls -s session:gone --short=false --json" {
			return nil, fmt.Errorf("session not found")
		}
		if response, ok := replies[key]; ok {
			return []byte(response), nil
		}
		t.Fatalf("unexpected Rex call: %s", key)
		return nil, nil
	}}
	got, err := x.ListPanes()
	want := []Pane{{ID: rexTestPane, CWD: "/project", Command: "pi"}, {ID: second, CWD: "/project/sub", Command: "claude"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("ListPanes() = %+v, %v; want %+v", got, err, want)
	}
}

func TestRexIdleRequiresForegroundOwnedStatus(t *testing.T) {
	for _, tc := range []struct {
		name    string
		records string
		idle    bool
	}{
		{"idle", `[{"state":"idle","owner":{"pid":42,"name":"node"}}]`, true},
		{"done", `[{"state":"done","owner":{"pid":42,"name":"node"}}]`, true},
		{"stale PID", `[{"state":"done","owner":{"pid":41,"name":"node"}}]`, false},
		{"reused PID", `[{"state":"done","owner":{"pid":42,"name":"zsh"}}]`, false},
		{"no owner", `[{"state":"done"}]`, false},
		{"empty", `[]`, false},
		{"working", `[{"state":"working","owner":{"pid":42,"name":"node"}}]`, false},
		{"blocked", `[{"state":"idle","owner":{"pid":42,"name":"node"}},{"state":"blocked","owner":{"pid":42,"name":"node"}}]`, false},
		{"unknown", `[{"state":"idle","owner":{"pid":42,"name":"node"}},{"state":"future","owner":{"pid":42,"name":"node"}}]`, false},
		{"unrelated working", `[{"state":"idle","owner":{"pid":42,"name":"node"}},{"state":"working","owner":{"pid":27,"name":"go"}}]`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := &Rex{run: func(_ context.Context, _ string, args ...string) ([]byte, error) {
				switch args[len(args)-1] {
				case "process":
					return []byte(rexTestForeground), nil
				case "program_status":
					return []byte(`{"records":` + tc.records + `}`), nil
				default:
					return nil, fmt.Errorf("unexpected Rex call: %v", args)
				}
			}}
			if got, err := x.IsIdle(rexTestPane); err != nil || got != tc.idle {
				t.Fatalf("IsIdle() = %t, %v; want %t, nil", got, err, tc.idle)
			}
		})
	}
}

func TestRexUsesNativePasteThenEnterAndDoesNotRetryWhenBlocked(t *testing.T) {
	const text = "--literal\nsecond line"
	var inputCalls []string
	state := "idle"
	x := &Rex{run: func(_ context.Context, input string, args ...string) ([]byte, error) {
		switch args[0] {
		case "block":
			if args[len(args)-1] == "process" {
				return []byte(rexTestForeground), nil
			}
			return []byte(`{"records":[{"state":"` + state + `","owner":{"pid":42,"name":"node"}}]}`), nil
		case "api":
			want := []string{"api", "call", "-s", rexTestPane, "block.event", "-"}
			if !reflect.DeepEqual(args, want) {
				t.Fatalf("paste target = %v, want %v", args, want)
			}
			var payload struct {
				BlockID string `json:"block_id"`
				Event   struct {
					Type    string `json:"type"`
					Payload struct {
						Text string `json:"text"`
					} `json:"payload"`
				} `json:"event"`
			}
			if err := json.Unmarshal([]byte(input), &payload); err != nil || payload.BlockID != rexTestPane || payload.Event.Type != "paste" || payload.Event.Payload.Text != text {
				t.Fatalf("paste request = %+v, %v", payload, err)
			}
			inputCalls = append(inputCalls, "paste")
		case "send-key":
			want := []string{"send-key", "-s", rexTestPane, "-b", rexTestPane, "enter"}
			if !reflect.DeepEqual(args, want) {
				t.Fatalf("Enter target = %v, want %v", args, want)
			}
			inputCalls = append(inputCalls, "enter")
		default:
			return nil, fmt.Errorf("unexpected Rex call: %v", args)
		}
		return nil, nil
	}}
	if err := x.Inject(rexTestPane, text); err != nil {
		t.Fatal(err)
	}
	state = "blocked"
	if busy, err := x.AwaitBusy(rexTestPane, time.Second); !busy || err != nil {
		t.Fatalf("AwaitBusy(blocked) = %t, %v; want true, nil", busy, err)
	}
	if err := x.PressEnter(rexTestPane); err != nil {
		t.Fatal(err)
	}
	if want := []string{"paste", "enter"}; !reflect.DeepEqual(inputCalls, want) {
		t.Fatalf("pane input = %v, want %v", inputCalls, want)
	}
}

func TestRexAwaitBusyBoundsStatusCall(t *testing.T) {
	called := false
	x := &Rex{run: func(ctx context.Context, _ string, _ ...string) ([]byte, error) {
		called = true
		if _, ok := ctx.Deadline(); !ok {
			t.Fatal("Rex status call lacks its caller's deadline")
		}
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	if busy, err := x.AwaitBusy(rexTestPane, 30*time.Millisecond); !called || busy || err != nil {
		t.Fatalf("AwaitBusy() = %t, %v (status called: %t); want false, nil after a bounded status call", busy, err, called)
	}
}
