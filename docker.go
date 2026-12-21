package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/client"
)

type Sandbox struct {
	cli       *client.Client
	container string
}

type ExecResult struct {
	ExitCode int
	Output   string
	TimedOut bool
}

func NewSandbox(cli *client.Client, container string) *Sandbox {
	return &Sandbox{cli: cli, container: container}
}

func (s *Sandbox) ExecCommand(ctx context.Context, command string, timeout time.Duration) (ExecResult, error) {
	return s.execWithTimeout(ctx, []string{"bash", "-c", command}, WorkDir, timeout)
}

func (s *Sandbox) runSimple(ctx context.Context, cmd []string) (string, error) {
	res, err := s.execWithTimeout(ctx, cmd, "", 30*time.Second)
	if err != nil {
		return "", err
	}
	if res.ExitCode != 0 {
		return res.Output, fmt.Errorf("%s exited with code %d: %s", cmd[0], res.ExitCode, strings.TrimSpace(res.Output))
	}
	return res.Output, nil
}

func (s *Sandbox) execWithTimeout(ctx context.Context, cmd []string, workdir string, timeout time.Duration) (ExecResult, error) {
	created, err := s.cli.ExecCreate(ctx, s.container, client.ExecCreateOptions{
		Cmd:          cmd,
		WorkingDir:   workdir,
		AttachStdout: true,
		AttachStderr: true,
		TTY:          false,
	})
	if err != nil {
		return ExecResult{}, fmt.Errorf("create exec: %w", err)
	}
	execID := created.ID

	attached, err := s.cli.ExecAttach(ctx, execID, client.ExecAttachOptions{TTY: false})
	if err != nil {
		return ExecResult{}, fmt.Errorf("attach exec: %w", err)
	}
	defer attached.Close()

	var buf bytes.Buffer
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = stdcopy.StdCopy(&buf, &buf, attached.Reader)
	}()

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	timedOut := false
	select {
	case <-done:
	case <-timer.C:
		timedOut = true
		s.killExec(execID, done)
	case <-ctx.Done():
		s.killExec(execID, done)
		return ExecResult{}, ctx.Err()
	}

	bg, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	inspected, err := s.cli.ExecInspect(bg, execID, client.ExecInspectOptions{})
	if err != nil {
		return ExecResult{}, fmt.Errorf("inspect exec: %w", err)
	}
	return ExecResult{ExitCode: inspected.ExitCode, Output: buf.String(), TimedOut: timedOut}, nil
}

func (s *Sandbox) killExec(execID string, done <-chan struct{}) {
	bg, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	inspected, err := s.cli.ExecInspect(bg, execID, client.ExecInspectOptions{})
	if err != nil {
		log.Printf("kill exec: inspect: %v", err)
		waitDone(done)
		return
	}
	containerPID, err := containerPID(inspected.PID)
	if err != nil {
		log.Printf("kill exec: resolve pid %d: %v", inspected.PID, err)
		waitDone(done)
		return
	}
	s.signalPID(containerPID, "TERM")
	select {
	case <-done:
		return
	case <-time.After(3 * time.Second):
	}
	s.signalPID(containerPID, "KILL")
	waitDone(done)
}

func waitDone(done <-chan struct{}) {
	select {
	case <-done:
	case <-time.After(5 * time.Second):
	}
}

func (s *Sandbox) signalPID(containerPID int, sig string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	created, err := s.cli.ExecCreate(ctx, s.container, client.ExecCreateOptions{
		Cmd: []string{"bash", "-c", "kill -" + sig + " -- -$1", "kill", strconv.Itoa(containerPID)},
	})
	if err != nil {
		log.Printf("kill exec: create kill %s: %v", sig, err)
		return
	}
	if _, err := s.cli.ExecStart(ctx, created.ID, client.ExecStartOptions{Detach: true}); err != nil {
		log.Printf("kill exec: start kill %s: %v", sig, err)
	}
}

func containerPID(hostPID int) (int, error) {
	if hostPID <= 0 {
		return 0, fmt.Errorf("invalid host pid %d", hostPID)
	}
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", hostPID))
	if err != nil {
		return 0, err
	}
	for _, line := range strings.Split(string(data), "\n") {
		if !strings.HasPrefix(line, "NSpid:") {
			continue
		}
		fields := strings.Fields(strings.TrimPrefix(line, "NSpid:"))
		if len(fields) == 0 {
			return 0, fmt.Errorf("empty NSpid line")
		}
		pid, err := strconv.Atoi(fields[len(fields)-1])
		if err != nil || pid <= 0 {
			return 0, fmt.Errorf("invalid NSpid value %q", fields[len(fields)-1])
		}
		return pid, nil
	}
	return 0, fmt.Errorf("NSpid not found")
}

func (s *Sandbox) CopyFile(ctx context.Context, srcPath, hash string) (string, error) {
	destPath := CopyPath(hash)
	parent := filepath.Dir(destPath)
	if _, err := s.runSimple(ctx, []string{"mkdir", "-p", "--", parent}); err != nil {
		return "", err
	}
	if _, err := s.runSimple(ctx, []string{"test", "-f", destPath}); err == nil {
		return destPath, nil
	}

	created, err := s.cli.ExecCreate(ctx, s.container, client.ExecCreateOptions{
		Cmd:          []string{"bash", "-c", "cat > \"$1\"", "copy", destPath},
		AttachStdin:  true,
		AttachStdout: true,
		AttachStderr: true,
		TTY:          false,
	})
	if err != nil {
		return "", fmt.Errorf("create exec: %w", err)
	}
	attached, err := s.cli.ExecAttach(ctx, created.ID, client.ExecAttachOptions{TTY: false})
	if err != nil {
		return "", fmt.Errorf("attach exec: %w", err)
	}
	defer attached.Close()

	var out bytes.Buffer
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = stdcopy.StdCopy(&out, &out, attached.Reader)
	}()

	sendErr := make(chan error, 1)
	go func() {
		f, err := os.Open(srcPath)
		if err == nil {
			_, err = io.Copy(attached.Conn, f)
			_ = f.Close()
		}
		if err == nil {
			err = attached.CloseWrite()
		}
		sendErr <- err
	}()

	if werr := <-sendErr; werr != nil {
		attached.Close()
		return "", fmt.Errorf("send file: %w", werr)
	}
	select {
	case <-done:
	case <-ctx.Done():
		attached.Close()
		return "", ctx.Err()
	}

	bg, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	inspected, err := s.cli.ExecInspect(bg, created.ID, client.ExecInspectOptions{})
	if err != nil {
		return "", fmt.Errorf("inspect exec: %w", err)
	}
	if inspected.ExitCode != 0 {
		return "", fmt.Errorf("copy file: exit code %d: %s", inspected.ExitCode, strings.TrimSpace(out.String()))
	}

	if info, err := os.Stat(srcPath); err == nil {
		mode := strconv.FormatInt(int64(info.Mode().Perm()), 8)
		if _, err := s.runSimple(ctx, []string{"chmod", mode, "--", destPath}); err != nil {
			return "", err
		}
	}
	return destPath, nil
}

func (s *Sandbox) ExportFile(ctx context.Context, srcPath, dstPath string) error {
	created, err := s.cli.ExecCreate(ctx, s.container, client.ExecCreateOptions{
		Cmd:          []string{"bash", "-c", `cat -- "$1"`, "export", srcPath},
		AttachStdout: true,
		AttachStderr: true,
		TTY:          false,
	})
	if err != nil {
		return fmt.Errorf("create exec: %w", err)
	}
	attached, err := s.cli.ExecAttach(ctx, created.ID, client.ExecAttachOptions{TTY: false})
	if err != nil {
		return fmt.Errorf("attach exec: %w", err)
	}
	defer attached.Close()

	out, err := os.OpenFile(dstPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = out.Close()
			_ = os.Remove(dstPath)
		}
	}()

	var errBuf bytes.Buffer
	done := make(chan error, 1)
	go func() {
		_, err := stdcopy.StdCopy(out, &errBuf, attached.Reader)
		done <- err
	}()

	select {
	case err := <-done:
		if err != nil {
			return fmt.Errorf("receive file: %w", err)
		}
	case <-ctx.Done():
		attached.Close()
		return ctx.Err()
	}

	bg, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	inspected, err := s.cli.ExecInspect(bg, created.ID, client.ExecInspectOptions{})
	if err != nil {
		return fmt.Errorf("inspect exec: %w", err)
	}
	if inspected.ExitCode != 0 {
		return fmt.Errorf("export file: exit code %d: %s", inspected.ExitCode, strings.TrimSpace(errBuf.String()))
	}
	if err := out.Close(); err != nil {
		return err
	}
	cleanup = false
	return nil
}
