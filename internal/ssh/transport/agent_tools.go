package transport

import (
	"context"
	"errors"
	"io"
	"strings"

	"github.com/tangoui/ohtty/internal/agent"
	"github.com/tangoui/ohtty/internal/ipc"
)

func (p *Process) AgentInventory(ctx context.Context, id agent.ID, version bool) (ipc.RemoteOutput, error) {
	client, err := p.currentClient()
	if err != nil {
		return ipc.RemoteOutput{}, err
	}
	session, err := client.NewSession()
	if err != nil {
		return ipc.RemoteOutput{}, err
	}
	defer session.Close()
	stop := context.AfterFunc(ctx, func() { _ = session.Close() })
	defer stop()
	var script strings.Builder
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
    identity=$(stat -Lc '%d:%i:%s:%Y' "$found" 2>/dev/null || stat -Lf '%d:%i:%z:%m' "$found" 2>/dev/null)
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
			return ipc.RemoteOutput{}, errors.New("unknown remote AI tool")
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
	out := &boundedOutput{limit: 96 << 10}
	session.Stdout, session.Stderr = out, io.Discard
	if err = session.Run("sh -lc " + quote(script.String())); err != nil {
		return ipc.RemoteOutput{}, err
	}
	if out.exceeded {
		return ipc.RemoteOutput{}, errors.New("remote AI inventory exceeded its limit")
	}
	return ipc.RemoteOutput{Data: out.Bytes()}, nil
}

func writeAgentProbe(script *strings.Builder, item agent.Descriptor) {
	script.WriteString("probe " + quote(string(item.ID)) + " " + quote(item.Program))
	if item.Alias != "" {
		script.WriteString(" " + quote(item.Alias))
	}
	script.WriteByte('\n')
}
