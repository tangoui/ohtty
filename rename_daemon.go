package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
	"time"

	"github.com/tangoui/ohtty/internal/client"
	"github.com/tangoui/ohtty/internal/ipc"
)

func stopLegacyDaemon(profile ipc.Profile) error {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	remote, err := client.Dial(ctx, profile)
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ECONNREFUSED) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("连接旧后台服务: %w", err)
	}
	defer remote.Close()
	if err := remote.Call(ctx, ipc.Control{Op: "shutdown"}, nil); err != nil && !errors.Is(err, io.ErrClosedPipe) {
		return fmt.Errorf("退出旧后台服务: %w", err)
	}
	select {
	case <-remote.Done():
	case <-ctx.Done():
		return fmt.Errorf("等待旧后台服务退出: %w", ctx.Err())
	}
	for ctx.Err() == nil {
		conn, err := ipc.Dial(ctx, profile)
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ECONNREFUSED) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("等待旧后台服务释放监听: %w", err)
		}
		conn.Close()
		time.Sleep(40 * time.Millisecond)
	}
	return fmt.Errorf("等待旧后台服务释放监听: %w", ctx.Err())
}

func waitDaemon(args []string) error {
	cfg, err := parseLaunch(args, "")
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	for ctx.Err() == nil {
		attempt, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
		remote, err := client.Dial(attempt, cfg.profile)
		if err == nil {
			err = remote.Call(attempt, ipc.Control{Op: "list"}, nil)
			remote.Close()
		}
		cancel()
		if err == nil {
			return nil
		}
		time.Sleep(75 * time.Millisecond)
	}
	return fmt.Errorf("等待 ohtty 后台启动: %w", ctx.Err())
}
