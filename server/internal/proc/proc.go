// Package proc starts and stops app process trees. Only it and package supervisor start or stop
// app processes. A process runs in its own process group (Unix) or Job Object (Windows), so Stop
// ends every child it started too.
package proc

import (
	"errors"
	"io"
	"os/exec"
	"sync"
	"time"
)

// WaitDelay bounds how long Wait keeps reading output after the process exits, when a child
// still holds the pipes.
const WaitDelay = 2 * time.Second

// Spec is what to run. A bare program name is looked up in PATH; a path with a separator is
// relative to Dir.
type Spec struct {
	Path   string
	Args   []string
	Dir    string
	Env    []string
	Stdout io.Writer
	Stderr io.Writer
	// GUI says the program has top-level windows and may have no console. On Windows, Stop then
	// asks its windows to close first (WM_CLOSE). Other systems ignore it: SIGTERM already works.
	GUI bool
	// Install marks the run of an app's installer mode (--install-update). The installer may
	// replace the program and start a helper that outlives it, and it must survive a crash of
	// HomeBase, so this run differs from every other: on Windows its job has no
	// KILL_ON_JOB_CLOSE and is kept after the direct child exits, on Linux the child has no
	// Pdeathsig. The caller must call WaitTree, which releases the job.
	Install bool
}

// Process is a started process tree.
type Process struct {
	// PID of the direct child.
	PID int
	// Group is the process group id (Unix) or the pid that names the job (Windows).
	Group int64
	// StartTime is the OS start time of the direct child, to tell a reused pid apart.
	StartTime int64

	cmd     *exec.Cmd
	gui     bool
	install bool
	tree    tree
	done    chan struct{}

	mu   sync.Mutex
	code int
}

// ExitUnknown is the exit code when the process could not report one.
const ExitUnknown = -1

// Start runs spec in a new process group or job. The returned process is already running.
func Start(spec Spec) (*Process, error) {
	if spec.Path == "" {
		return nil, errors.New("no program to run")
	}
	cmd := exec.Command(spec.Path, spec.Args...) //nolint:gosec // approved manifest command, no shell
	cmd.Dir = spec.Dir
	cmd.Env = spec.Env
	cmd.Stdout = spec.Stdout
	cmd.Stderr = spec.Stderr
	cmd.WaitDelay = WaitDelay
	p := &Process{cmd: cmd, gui: spec.GUI, install: spec.Install, done: make(chan struct{}), code: ExitUnknown}
	if err := p.start(); err != nil {
		return nil, err
	}
	go p.wait()
	return p, nil
}

func (p *Process) wait() {
	err := p.cmd.Wait()
	code := ExitUnknown
	if p.cmd.ProcessState != nil {
		code = p.cmd.ProcessState.ExitCode()
	}
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) && !errors.Is(err, exec.ErrWaitDelay) && code == 0 {
		code = ExitUnknown
	}
	// An install run keeps its job until WaitTree: the installer may still run in it.
	if !p.install {
		p.tree.release()
	}
	p.mu.Lock()
	p.code = code
	p.mu.Unlock()
	close(p.done)
}

// Done is closed when the direct child has exited.
func (p *Process) Done() <-chan struct{} { return p.done }

// ExitCode is the exit code after Done; ExitUnknown for a signal or an unknown end.
func (p *Process) ExitCode() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.code
}

// Stop asks the whole tree to end, waits up to grace, then kills it. It returns when the direct
// child has exited.
func (p *Process) Stop(grace time.Duration) {
	select {
	case <-p.done:
		p.tree.kill() // children left behind by a child that already exited
		return
	default:
	}
	if err := p.tree.interrupt(); err == nil {
		select {
		case <-p.done:
			p.tree.kill()
			return
		case <-time.After(grace):
		}
	}
	p.tree.kill()
	<-p.done
}

// WaitTree waits until the direct child has exited and every process it started is gone, for at
// most timeout. It returns true when the tree became empty in time. On a timeout it ends the
// tree and returns false. Afterwards it releases the job, so call it once, for an install run.
func (p *Process) WaitTree(timeout time.Duration) bool {
	<-p.done
	empty := p.tree.waitEmpty(timeout)
	if !empty {
		p.tree.kill()
	}
	p.tree.release()
	return empty
}
