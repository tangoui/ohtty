package daemon

import (
	"context"
	"errors"
	"fmt"
	"github.com/tangoui/ohtty/internal/envscrub"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

const loginPathTimeout = 20 * time.Second
const loginPathTTL = time.Hour

type loginPathRecord struct {
	Shell, Inherited, Path string
	At                     time.Time
}

var cachedLoginPath struct {
	sync.Mutex
	loginPathRecord
}

func loginPath(shell string, refresh bool) (string, error) {
	record, err := loginPathContext(context.Background(), shell, refresh, loginPathRecord{})
	return record.Path, err
}

func loginPathContext(parent context.Context, shell string, refresh bool, persisted loginPathRecord) (loginPathRecord, error) {
	inherited := os.Getenv("PATH")
	cachedLoginPath.Lock()
	if !refresh {
		for _, record := range []loginPathRecord{cachedLoginPath.loginPathRecord, persisted} {
			if record.Shell == shell && record.Inherited == inherited && time.Since(record.At) < loginPathTTL {
				cachedLoginPath.loginPathRecord = record
				cachedLoginPath.Unlock()
				return record, nil
			}
		}
	}
	cachedLoginPath.Unlock()
	ctx, cancel := context.WithTimeout(parent, loginPathTimeout)
	defer cancel()
	value, err := readLoginPath(ctx, shell)
	if err != nil {
		return loginPathRecord{}, err
	}
	record := loginPathRecord{Shell: shell, Inherited: inherited, Path: value, At: time.Now()}
	cachedLoginPath.Lock()
	cachedLoginPath.loginPathRecord = record
	cachedLoginPath.Unlock()
	return record, nil
}

func readLoginPath(ctx context.Context, shell string) (string, error) {
	const marker = "ohtty-login-path="
	command := exec.CommandContext(ctx, shell, "-l", "-c", "printf '\\n"+marker+"%s\\n' \"$PATH\"")
	command.WaitDelay = time.Second
	command.Env = envscrub.Environ()
	data, err := command.Output()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return "", errors.New("检测登录 Shell 的 PATH 超时，请重试")
	}
	if err != nil {
		return "", fmt.Errorf("读取登录 Shell 的 PATH 失败：%w", err)
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		if value, ok := strings.CutPrefix(line, marker); ok {
			return value, nil
		}
	}
	return "", errors.New("登录 Shell 未返回 PATH，请重试")
}
