package worker

import (
	"context"
	"strings"
	"testing"
)

func TestRebootHint(t *testing.T) {
	for _, test := range []struct {
		name       string
		hint       string
		code       int
		wantSignal bool
		wantError  bool
	}{
		{"current boot", "", 0, false, false},
		{"required", "Reboot is required to fully utilize these updates.", 1, true, false},
		{"missing plugin", "No such command: needs-restarting", 1, false, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			version := "1"
			var signaled bool
			run := func(_ context.Context, program string, args ...string) (string, int) {
				switch program {
				case "rpm":
					return version, 0
				case "dnf":
					if args[len(args)-1] == "-r" {
						return test.hint, test.code
					}
					version = "2"
				case "touch":
					signaled = true
				default:
					t.Fatalf("unexpected command %s %s", program, strings.Join(args, " "))
				}
				return "", 0
			}
			result := operate(t.Context(), "fixture", run)
			if result.Outcome != "Updated" || result.ExitCode != 0 || signaled != test.wantSignal ||
				result.RebootRequested != signaled || (result.RebootError != "") != test.wantError {
				t.Fatalf("result %+v, signaled %t", result, signaled)
			}
		})
	}
}

func TestRejectLateStart(t *testing.T) {
	for _, deadline := range []string{"2000-01-01T00:00:00Z", "invalid"} {
		got := Host(t.Context(), "fixture", deadline)
		if got.Outcome != "Failed" || got.ExitCode != -1 || !strings.Contains(got.Message, "deadline") {
			t.Fatalf("deadline %q: %+v", deadline, got)
		}
	}
}
