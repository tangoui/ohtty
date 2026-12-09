package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/core/aicontrol"
	"github.com/tangoui/ohtty/internal/core/ipc"
)

func runAI(role string, args []string, in io.Reader, out, stderr io.Writer) int {
	args, root, err := aiArguments(args)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	if role == "ctl" {
		h := slices.DeleteFunc(slices.Clone(args), func(arg string) bool { return arg == "--json" })
		if len(h) == 0 || h[0] == "--help" || h[0] == "help" {
			return aicontrol.RunCLI(context.Background(), args, out, stderr, nil)
		}
	} else if len(args) != 0 {
		fmt.Fprintln(stderr, "Usage: ohtty mcp [--data-dir directory]")
		return 2
	}
	hint := ipc.AIHint{Session: os.Getenv("OHTTY_SESSION_ID"), Pane: os.Getenv("OHTTY_PANE_ID")}
	if root == "" && hint.Pane != "" {
		root = os.Getenv("OHTTY_IPC_ENDPOINT")
	}
	if defaultProfile, err := ipc.NewProfile(""); err == nil && root == defaultProfile.Root {
		root = ""
	}
	profile, err := ipc.NewProfile(root)
	if err == nil {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		dialCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		connection, dialErr := aicontrol.Dial(dialCtx, profile, hint)
		cancel()
		err = dialErr
		if err == nil {
			defer connection.Close()
			if role == "ctl" {
				return aicontrol.RunCLI(ctx, args, out, stderr, connection)
			}
			err = aicontrol.ServeStdio(ctx, in, out, connection)
			if err == nil {
				return 0
			}
		}
	}
	if role == "ctl" && slices.Contains(args, "--json") {
		_ = json.NewEncoder(out).Encode(map[string]string{"code": "ipc", "error": err.Error()})
	} else {
		fmt.Fprintln(stderr, err)
	}
	return 1
}

func aiArguments(args []string) ([]string, string, error) {
	var root string
	var remaining []string
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		name, value, inline := strings.Cut(arg, "=")
		if name != "--data-dir" {
			remaining = append(remaining, arg)
			continue
		}
		if !inline && len(args) > 0 && !strings.HasPrefix(args[0], "--") {
			value, args = args[0], args[1:]
		}
		if value == "" || root != "" {
			return nil, "", fmt.Errorf("provide --data-dir once with a directory")
		}
		root = value
	}
	return remaining, root, nil
}
