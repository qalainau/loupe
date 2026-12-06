package runner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"syscall"
	"time"
)

// Process wraps a managed local application command started via --cmd.
type Process struct {
	cmd *exec.Cmd
}

// Start launches command via `sh -c` in its own process group and waits until readyURL responds.
func Start(ctx context.Context, command, readyURL string, waitTimeout time.Duration) (*Process, error) {
	if command == "" {
		return nil, nil
	}
	if waitTimeout <= 0 {
		waitTimeout = 20 * time.Second
	}

	cmd := exec.Command("sh", "-c", command)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start command %q: %w", command, err)
	}
	proc := &Process{cmd: cmd}

	if readyURL != "" {
		if err := waitReady(ctx, readyURL, waitTimeout); err != nil {
			proc.Stop()
			return nil, err
		}
	}
	return proc, nil
}

// Stop terminates the entire process group started by Start.
func (p *Process) Stop() {
	if p == nil || p.cmd == nil || p.cmd.Process == nil {
		return
	}
	pgid, err := syscall.Getpgid(p.cmd.Process.Pid)
	if err == nil && pgid > 0 {
		_ = syscall.Kill(-pgid, syscall.SIGTERM)
		time.Sleep(150 * time.Millisecond)
		_ = syscall.Kill(-pgid, syscall.SIGKILL)
	} else {
		_ = p.cmd.Process.Kill()
	}
	_, _ = p.cmd.Process.Wait()
}

func waitReady(ctx context.Context, targetURL string, timeout time.Duration) error {
	client := &http.Client{Timeout: 2 * time.Second}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
		if err != nil {
			return err
		}
		resp, err := client.Do(req)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode < 500 {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
	}
	return errors.New("timed out waiting for app at " + targetURL)
}
