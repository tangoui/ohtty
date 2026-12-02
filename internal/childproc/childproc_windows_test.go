package childproc

import (
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/windows"
)

func TestBackgroundHidesConsoleAndKeepsOutput(t *testing.T) {
	cmd := exec.Command(os.Getenv("ComSpec"), "/c", "echo ready")
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP}
	Background(cmd)
	flags := cmd.SysProcAttr.CreationFlags
	if flags&windows.CREATE_NO_WINDOW == 0 || flags&windows.CREATE_NEW_PROCESS_GROUP == 0 {
		t.Fatalf("creation flags = %#x", flags)
	}
	out, err := cmd.Output()
	if err != nil || strings.TrimSpace(string(out)) != "ready" {
		t.Fatalf("console program output %q, %v", out, err)
	}
}
