package worker

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"time"

	api "github.com/sanfouse/rpm-update-operator/api/v1alpha1"
)

var packageName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9+._-]{0,254}$`)

type command func(context.Context, string, ...string) (string, int)

func Host(ctx context.Context, name, startDeadline string) api.PackageResult {
	if startDeadline != "" {
		deadline, err := time.Parse(time.RFC3339Nano, startDeadline)
		if err != nil || !time.Now().Before(deadline) {
			return api.PackageResult{Outcome: "Failed", ExitCode: -1, Message: "invalid or expired worker start deadline"}
		}
	}
	return operate(ctx, name, hostCommand)
}

func hostCommand(ctx context.Context, program string, args ...string) (string, int) {
	prefix := []string{"--target", "1", "--mount", "--uts", "--ipc", "--net", "--pid", "--root", "--wd", "--", "env", "LC_ALL=C", program}
	out, err := exec.CommandContext(ctx, "nsenter", append(prefix, args...)...).CombinedOutput()
	code := 0
	if err != nil {
		exit, ok := errors.AsType[*exec.ExitError](err)
		if !ok {
			return err.Error(), -1
		}
		code = exit.ExitCode()
	}
	return strings.TrimSpace(string(out)), code
}

func diagnostic(output string) string {
	s := []rune(strings.ToValidUTF8(output, "?"))
	if len(s) > 160 {
		return "…" + string(s[len(s)-160:])
	}
	return string(s)
}

func operate(ctx context.Context, name string, run command) api.PackageResult {
	if name == "" {
		out, code := run(ctx, "dnf", "-q", "--refresh", "check-update")
		switch code {
		case 0:
			return api.PackageResult{Outcome: "Current"}
		case 100:
			return api.PackageResult{Outcome: "UpdatesAvailable", ExitCode: code}
		default:
			return api.PackageResult{Outcome: "Failed", ExitCode: code, Message: diagnostic(out)}
		}
	}
	if !packageName.MatchString(name) {
		return api.PackageResult{Outcome: "Failed", ExitCode: -1, Message: "invalid RPM name"}
	}
	version := func() (string, int) {
		return run(ctx, "rpm", "-q", "--qf", "%{EPOCHNUM}:%{VERSION}-%{RELEASE}.%{ARCH}\\n", "--", name)
	}
	before, code := version()
	if code != 0 {
		return api.PackageResult{Outcome: "Failed", ExitCode: code, Message: diagnostic(before)}
	}
	out, code := run(ctx, "dnf", "-q", "-y", "--refresh", "upgrade", "--", name)
	r := api.PackageResult{Outcome: "Failed", ExitCode: code, Before: diagnostic(before)}
	if code != 0 {
		r.Message = diagnostic(out)
		return r
	}
	after, code := version()
	if code != 0 {
		r.ExitCode, r.Message = code, diagnostic(after)
		return r
	}
	r.After = diagnostic(after)
	if before == after {
		r.Outcome = "Current"
		return r
	}
	r.Outcome = "Updated"
	requestRebootIfNeeded(ctx, run, &r)
	return r
}

func requestRebootIfNeeded(ctx context.Context, run command, r *api.PackageResult) {
	out, code := run(ctx, "dnf", "-q", "needs-restarting", "-r")
	switch {
	case code == 0:
	case code == 1 && strings.Contains(strings.ToLower(out), "reboot is required"):
		if msg, rc := run(ctx, "touch", "/run/rpm-update-reboot-required"); rc != 0 {
			r.RebootError = fmt.Sprintf("touch (%d): %s", rc, diagnostic(msg))
		} else {
			r.RebootRequested = true
		}
	default:
		r.RebootError = fmt.Sprintf("needs-restarting (%d): %s", code, diagnostic(out))
	}
}
