package performance

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

// Give every owned command its own process group. A browser or go test
// timeout must also stop the subprocesses it launched.
type child struct {
	pid  int
	done chan struct{}
	err  error
}

func (db *database) launch(name string, env []string, program string, args ...string) (*child, error) {
	log, err := os.OpenFile(filepath.Join(db.Root, name+".log"), os.O_CREATE|os.O_TRUNC|os.O_WRONLY|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	defer log.Close()
	if err := log.Chmod(0600); err != nil {
		return nil, err
	}
	cmd := exec.Command(program, args...)
	cmd.Env = env
	cmd.Stdout, cmd.Stderr = log, log
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	p := &child{pid: cmd.Process.Pid, done: make(chan struct{})}
	go func() {
		p.err = cmd.Wait()
		close(p.done)
	}()
	return p, nil
}

func (p *child) stop(grace time.Duration) {
	_ = syscall.Kill(-p.pid, syscall.SIGTERM)
	select {
	case <-p.done:
	case <-time.After(grace):
		_ = syscall.Kill(-p.pid, syscall.SIGKILL)
		<-p.done
	}
}

func (db *database) invoke(ctx context.Context, name string, timeout time.Duration, env []string, program string, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return err
	}
	p, err := db.launch(name, env, program, args...)
	if err != nil {
		return err
	}
	defer p.stop(5 * time.Second)
	select {
	case <-ctx.Done():
		return fmt.Errorf("%s: %w", name, ctx.Err())
	case <-p.done:
		if p.err != nil {
			return fmt.Errorf("local %s: %w", name, p.err)
		}
		return nil
	}
}
