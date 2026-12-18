package proc

import (
	"errors"
	"fmt"
	"math"
	"os/exec"
	"strconv"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	ntdll           = windows.NewLazySystemDLL("ntdll.dll")
	ntResumeProcess = ntdll.NewProc("NtResumeProcess")
)

type tree struct {
	mu  sync.Mutex
	job windows.Handle
	// port is the I/O completion port of an install run's job; it hears when the job is empty.
	port windows.Handle
	pid  int
	gui  bool
}

// jobAssociateCompletionPort is JOBOBJECT_ASSOCIATE_COMPLETION_PORT, which x/sys does not define.
type jobAssociateCompletionPort struct {
	CompletionKey  uintptr
	CompletionPort windows.Handle
}

const (
	// jobObjectMsgActiveProcessZero is JOB_OBJECT_MSG_ACTIVE_PROCESS_ZERO: no process is left in
	// the job.
	jobObjectMsgActiveProcessZero = 4
	// jobKey tags the messages of the job on the completion port.
	jobKey = 1
)

func (p *Process) start() error {
	// Suspended until it is inside the job, so no child can start outside it.
	p.cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: windows.CREATE_SUSPENDED | windows.CREATE_NEW_PROCESS_GROUP,
	}
	if err := p.cmd.Start(); err != nil {
		return err
	}
	pid := p.cmd.Process.Pid
	fail := func(err error) error {
		_ = p.cmd.Process.Kill()
		_ = p.cmd.Wait()
		return err
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return fail(fmt.Errorf("create job: %w", err))
	}
	var port windows.Handle
	if p.install {
		// The one job without KILL_ON_JOB_CLOSE and without breakaway flags: the installer and
		// its helpers stay in it and may outlive HomeBase. A completion port tells when it is empty.
		if port, err = associatePort(job); err != nil {
			_ = windows.CloseHandle(job)
			return fail(err)
		}
	} else {
		info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{
			BasicLimitInformation: windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{
				LimitFlags: windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE,
			},
		}
		if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
			uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
			_ = windows.CloseHandle(job)
			return fail(fmt.Errorf("set job limits: %w", err))
		}
	}
	closeJob := func() {
		_ = windows.CloseHandle(job)
		if port != 0 {
			_ = windows.CloseHandle(port)
		}
	}
	h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE|
		windows.PROCESS_SUSPEND_RESUME|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid)) //nolint:gosec // pid from the OS
	if err != nil {
		closeJob()
		return fail(fmt.Errorf("open process: %w", err))
	}
	defer func() { _ = windows.CloseHandle(h) }()
	if err := windows.AssignProcessToJobObject(job, h); err != nil {
		closeJob()
		return fail(fmt.Errorf("assign job: %w", err))
	}
	if r, _, _ := ntResumeProcess.Call(uintptr(h)); r != 0 {
		_ = windows.TerminateJobObject(job, 1)
		closeJob()
		return fail(fmt.Errorf("resume process: NTSTATUS 0x%x", r))
	}
	p.PID, p.Group = pid, int64(pid)
	p.tree = tree{job: job, port: port, pid: pid, gui: p.gui}
	p.StartTime, _ = processStartTime(h)
	return nil
}

var (
	user32                       = windows.NewLazySystemDLL("user32.dll")
	procEnumWindows              = user32.NewProc("EnumWindows")
	procGetWindowThreadProcessID = user32.NewProc("GetWindowThreadProcessId")
	procPostMessageW             = user32.NewProc("PostMessageW")
	procIsWindowVisible          = user32.NewProc("IsWindowVisible")
	procGetWindow                = user32.NewProc("GetWindow")
	procGetWindowLongW           = user32.NewProc("GetWindowLongW")
)

const (
	wmClose        = 0x0010
	gwOwner        = 4
	wsExToolWindow = 0x00000080
)

// gwlExStyle is GWL_EXSTYLE (-20) as the 32-bit int GetWindowLongW takes.
var gwlExStyle = uintptr(0xFFFFFFEC)

// enumWindowsCallback is created once at package level: Go never frees a callback made by
// syscall.NewCallback and caps them per process (about 2000), so making one per call would
// eventually panic in a long-running HomeBase. The per-call state lives in package-level
// variables, not in lParam: a pointer to a stack variable carried as a uintptr could go stale if
// the goroutine stack moves while EnumWindows runs the callback. enumMu is held for the whole
// EnumWindows call, so the variables belong to one call at a time; stops are rare, so
// serialising them is fine.
var enumWindowsCallback = syscall.NewCallback(enumWindowsProc)

var (
	enumMu      sync.Mutex
	enumPID     uint32    // target pid of the call in progress
	enumVisible []uintptr // visible app windows found by the call in progress
	enumHidden  []uintptr // hidden app windows found by the call in progress
)

// isAppWindow reports whether hwnd is a window of the app itself. Windows with an owner (dialogs,
// input method windows) and tool windows, which never show in the taskbar, are helpers of a
// toolkit. Closing one can break the program: Tauri quits through a message to its tool window
// "Tao Thread Event Target", so without that window it never ends.
func isAppWindow(hwnd uintptr) bool {
	if owner, _, _ := procGetWindow.Call(hwnd, gwOwner); owner != 0 {
		return false
	}
	ex, _, _ := procGetWindowLongW.Call(hwnd, gwlExStyle)
	return ex&wsExToolWindow == 0
}

func enumWindowsProc(hwnd, _ uintptr) uintptr {
	var owner uint32
	_, _, _ = procGetWindowThreadProcessID.Call(hwnd, uintptr(unsafe.Pointer(&owner)))
	if owner == enumPID && isAppWindow(hwnd) {
		if visible, _, _ := procIsWindowVisible.Call(hwnd); visible != 0 {
			enumVisible = append(enumVisible, hwnd)
		} else {
			enumHidden = append(enumHidden, hwnd)
		}
	}
	return 1 // keep enumerating
}

// closeWindows posts WM_CLOSE to the app windows of pid and returns how many took it: the visible
// ones, or the hidden ones when none is visible (an app hidden to the tray). A window that ignores
// the message is ended by the job kill after the grace period.
func closeWindows(pid uint32) int {
	enumMu.Lock()
	defer enumMu.Unlock()
	enumPID, enumVisible, enumHidden = pid, nil, nil
	_, _, _ = procEnumWindows.Call(enumWindowsCallback, 0)
	targets := enumVisible
	if len(targets) == 0 {
		targets = enumHidden
	}
	closed := 0
	for _, hwnd := range targets {
		if r, _, _ := procPostMessageW.Call(hwnd, wmClose, 0, 0); r != 0 {
			closed++
		}
	}
	return closed
}

func (t *tree) interrupt() error {
	if t.gui && closeWindows(uint32(t.pid)) > 0 { //nolint:gosec // pid from the OS
		return nil
	}
	return windows.GenerateConsoleCtrlEvent(windows.CTRL_BREAK_EVENT, uint32(t.pid)) //nolint:gosec // pid from the OS
}

func (t *tree) kill() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.job != 0 {
		_ = windows.TerminateJobObject(t.job, 1)
	}
}

// release closes the job. KILL_ON_JOB_CLOSE ends any child still in it, except in an install
// run's job, which has no such flag.
func (t *tree) release() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.job != 0 {
		_ = windows.CloseHandle(t.job)
		t.job = 0
	}
	if t.port != 0 {
		_ = windows.CloseHandle(t.port)
		t.port = 0
	}
}

// associatePort makes a completion port that receives the job's messages.
func associatePort(job windows.Handle) (windows.Handle, error) {
	port, err := windows.CreateIoCompletionPort(windows.InvalidHandle, 0, 0, 1)
	if err != nil {
		return 0, fmt.Errorf("create completion port: %w", err)
	}
	assoc := jobAssociateCompletionPort{CompletionKey: jobKey, CompletionPort: port}
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectAssociateCompletionPortInformation,
		uintptr(unsafe.Pointer(&assoc)), uint32(unsafe.Sizeof(assoc))); err != nil {
		_ = windows.CloseHandle(port)
		return 0, fmt.Errorf("associate completion port: %w", err)
	}
	return port, nil
}

// waitEmpty blocks on the job's completion port until it reports that no process is left in the
// job, or timeout passes. The message is queued when the last process ends, so it is not missed
// when the job emptied before the wait began. There is no polling.
func (t *tree) waitEmpty(timeout time.Duration) bool {
	t.mu.Lock()
	port := t.port
	t.mu.Unlock()
	if port == 0 {
		return true
	}
	deadline := time.Now().Add(timeout)
	for {
		left := time.Until(deadline)
		if left <= 0 {
			return false
		}
		var msg uint32
		var key uintptr
		var ov *windows.Overlapped
		ms := uint32(min(left.Milliseconds()+1, math.MaxInt32)) //nolint:gosec // bounded above
		err := windows.GetQueuedCompletionStatus(port, &msg, &key, &ov, ms)
		switch {
		case err == nil:
			if key == jobKey && msg == jobObjectMsgActiveProcessZero {
				return true
			}
		case errors.Is(err, windows.WAIT_TIMEOUT):
		default:
			return false
		}
	}
}

func processStartTime(h windows.Handle) (int64, error) {
	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(h, &created, &exited, &kernel, &user); err != nil {
		return 0, err
	}
	return created.Nanoseconds(), nil
}

// StartTime is the creation time of pid in nanoseconds since the epoch.
func StartTime(pid int) (int64, error) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid)) //nolint:gosec // pid from the OS
	if err != nil {
		return 0, err
	}
	defer func() { _ = windows.CloseHandle(h) }()
	var code uint32
	if err := windows.GetExitCodeProcess(h, &code); err == nil && code != 259 { // STILL_ACTIVE
		return 0, errors.New("process has exited")
	}
	return processStartTime(h)
}

// StopGroup ends a process tree left from an earlier HomeBase run. Its job closed with that run,
// so the tree is ended by pid with taskkill.
func StopGroup(pid int, _ int64, _ time.Duration) error {
	if pid <= 0 {
		return errors.New("invalid pid")
	}
	out, err := exec.Command("taskkill", "/PID", strconv.Itoa(pid), "/T", "/F").CombinedOutput() //nolint:gosec // fixed program, numeric pid
	if err != nil {
		return fmt.Errorf("taskkill: %w: %s", err, out)
	}
	return nil
}
