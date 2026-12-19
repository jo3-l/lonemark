package notify

import (
	"context"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
)

// desktopChannel shows desktop notifications, with osascript on macOS or
// notify-send on Linux.
type desktopChannel struct{}

// newDesktopChannel returns a desktop channel, or an error if this system
// isn't supported.
func newDesktopChannel() (*desktopChannel, error) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		return nil, fmt.Errorf("desktop notifications aren't supported on %s", runtime.GOOS)
	}
	return &desktopChannel{}, nil
}

func (*desktopChannel) Name() string { return "desktop" }

func (*desktopChannel) Send(ctx context.Context, title, message string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.CommandContext(ctx, "osascript",
			"-e", "on run argv",
			"-e", "display notification (item 2 of argv) with title (item 1 of argv)",
			"-e", "end run",
			title, message)
	case "linux":
		cmd = exec.CommandContext(ctx, "notify-send", "--", title, message)
	default:
		return fmt.Errorf("desktop notifications aren't supported on %s", runtime.GOOS)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s: %w: %s", cmd.Args[0], err, strings.TrimSpace(string(out)))
	}
	return nil
}
