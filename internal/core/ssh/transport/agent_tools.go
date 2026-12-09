package transport

import (
	"context"
	"errors"
	"io"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"golang.org/x/crypto/ssh"
)

func (p *Process) AgentInventory(ctx context.Context, id agent.ID, version bool) (ipc.RemoteOutput, error) {
	data, err := agentInventoryOutput(ctx, id, version, nil, p.runAgentProbe)
	return ipc.RemoteOutput{Data: data}, err
}

func (p *Process) CachedAgentInventory(ctx context.Context, scan ipc.AgentInventoryScan) ([]agent.Inventory, ipc.AgentInventoryScan, error) {
	return cachedAgentInventory(ctx, scan, p.runAgentProbe)
}

type agentProbeRunner func(context.Context, string, int, bool) ([]byte, error)

func cachedAgentInventory(ctx context.Context, scan ipc.AgentInventoryScan, run agentProbeRunner) ([]agent.Inventory, ipc.AgentInventoryScan, error) {
	if time.Since(scan.LoginPathAt) >= time.Hour {
		scan.LoginPath, scan.LoginPathAt = "", time.Time{}
	}
	data, err := agentInventoryOutput(ctx, "", false, &scan, run)
	if err != nil {
		return nil, scan, err
	}
	if scan.LoginPathAt.IsZero() {
		for line := range strings.SplitSeq(string(data), "\n") {
			if value, ok := strings.CutPrefix(line, "OHTTY_AGENT_PATH\t"); ok && !strings.ContainsAny(value, "\x00\r") {
				scan.LoginPath, scan.LoginPathAt = value, time.Now()
			}
		}
		if scan.LoginPathAt.IsZero() {
			return nil, scan, i18n.NewError("backend.sshLoginPathMissing")
		}
	}
	items, _ := agent.ParseRemoteInventory(agent.Catalog(), string(data))
	// Keep SSH channels available for the terminal and file operations.
	scan.Versions = agent.InventoryVersions(items, scan.Versions, 4, func(instance agent.Instance) (string, bool) {
		probe, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		command := "PATH=" + quote(scan.LoginPath) + " exec " + quote(instance.Path) + " --version </dev/null 2>&1"
		out, err := run(probe, command, 4096, true)
		return agent.ParseVersion(string(out)), err == nil
	})
	return items, scan, ctx.Err()
}

func (p *Process) runAgentProbe(ctx context.Context, command string, limit int, truncate bool) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	client, err := p.currentClient()
	if err != nil {
		return nil, err
	}
	session, err := client.NewSession()
	if err != nil {
		return nil, err
	}
	defer session.Close()
	stop := context.AfterFunc(ctx, func() {
		_ = session.Signal(ssh.SIGKILL)
		_ = session.Close()
	})
	defer stop()
	out := &boundedOutput{limit: limit}
	session.Stdout, session.Stderr = out, io.Discard
	if err = session.Run(command); err != nil {
		return nil, err
	}
	if out.exceeded && !truncate {
		return nil, errors.New("remote AI inventory exceeded its limit")
	}
	return out.Bytes(), nil
}

func agentInventoryOutput(ctx context.Context, id agent.ID, version bool, scan *ipc.AgentInventoryScan, run agentProbeRunner) ([]byte, error) {
	var script strings.Builder
	shell := "sh -lc "
	if scan != nil {
		if scan.LoginPathAt.IsZero() {
			script.WriteString("printf 'OHTTY_AGENT_PATH\\t%s\\n' \"$PATH\"\n")
		} else {
			shell = "sh -c "
			script.WriteString("export PATH=" + quote(scan.LoginPath) + "\n")
		}
	}
	script.WriteString(`
probe() {
  identifier=$1
  shift
  for cmd do
    found=$(command -v "$cmd" 2>/dev/null) || continue
    case "$found" in /*) ;; *) continue;; esac
    [ -f "$found" ] && [ -x "$found" ] || continue
    real=$(realpath "$found" 2>/dev/null || readlink -f "$found" 2>/dev/null) || real=$found
    ver=''
    if [ "$probe_version" = yes ]; then
      ver=$("$found" --version 2>/dev/null </dev/null | head -c 256 | tr '\r\n\t' '   ')
    fi
    identity=$(stat -Lc '%s:%y' "$found" 2>/dev/null || stat -Lf '%z:%Fm' "$found" 2>/dev/null)
    [ -n "$identity" ] || identity=unknown
    printf 'OHTTY_AGENT\t%s\t%s\t%s\t%s\t%s\n' "$identifier" "$found" "$real" "$ver" "$identity"
    return
  done
}
`)
	if version {
		script.WriteString("probe_version=yes\n")
	} else {
		script.WriteString("probe_version=no\n")
	}
	if id != "" {
		item, ok := agent.Lookup(id)
		if !ok {
			return nil, errors.New("unknown remote AI tool")
		}
		writeAgentProbe(&script, item)
		for _, name := range []string{"npm", "brew", "bash", "curl"} {
			script.WriteString("probe " + quote("manager:"+name) + " " + quote(name) + "\n")
		}
		script.WriteString("if npmroot=$(npm root --global 2>/dev/null); then printf 'OHTTY_AGENT\\tmanager:npmroot\\t%s\\t%s\\t\\troot\\n' \"$npmroot\" \"$npmroot\"; fi\n")
	} else {
		for _, item := range agent.Catalog() {
			writeAgentProbe(&script, item)
		}
	}
	return run(ctx, shell+quote(script.String()), 96<<10, false)
}

func writeAgentProbe(script *strings.Builder, item agent.Descriptor) {
	script.WriteString("probe " + quote(string(item.ID)) + " " + quote(item.Program))
	if item.Alias != "" {
		script.WriteString(" " + quote(item.Alias))
	}
	script.WriteByte('\n')
}
