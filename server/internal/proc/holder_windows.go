package proc

import (
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	iphlpapi            = windows.NewLazySystemDLL("iphlpapi.dll")
	getExtendedTCPTable = iphlpapi.NewProc("GetExtendedTcpTable")
)

const (
	afInet                 = 2
	tcpTableOwnerPIDListen = 3
)

type tcpRowOwnerPID struct {
	State, LocalAddr, LocalPort, RemoteAddr, RemotePort, OwningPID uint32
}

// PortHolder reads the IPv4 listener table and the owning process name. Best effort.
func PortHolder(port int) (Holder, bool) {
	var size uint32
	_, _, _ = getExtendedTCPTable.Call(0, uintptr(unsafe.Pointer(&size)), 0, afInet, tcpTableOwnerPIDListen, 0)
	if size == 0 {
		return Holder{}, false
	}
	buf := make([]byte, size)
	if r, _, _ := getExtendedTCPTable.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), 0,
		afInet, tcpTableOwnerPIDListen, 0); r != 0 {
		return Holder{}, false
	}
	n := *(*uint32)(unsafe.Pointer(&buf[0]))
	rowSize := unsafe.Sizeof(tcpRowOwnerPID{})
	for i := range uintptr(n) {
		off := 4 + i*rowSize
		if off+rowSize > uintptr(len(buf)) {
			break
		}
		row := (*tcpRowOwnerPID)(unsafe.Pointer(&buf[off])) //nolint:gosec // row inside the table returned by the API
		// The port is in network byte order in the low 16 bits.
		p := int((row.LocalPort&0xff)<<8 | (row.LocalPort>>8)&0xff)
		if p == port {
			pid := int(row.OwningPID)
			return Holder{PID: pid, Name: processName(pid)}, true
		}
	}
	return Holder{}, false
}

func processName(pid int) string {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid)) //nolint:gosec // pid from the OS
	if err != nil {
		return ""
	}
	defer func() { _ = windows.CloseHandle(h) }()
	buf := make([]uint16, windows.MAX_PATH)
	size := uint32(len(buf)) //nolint:gosec // MAX_PATH fits in uint32
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &size); err != nil {
		return ""
	}
	return filepath.Base(windows.UTF16ToString(buf[:size]))
}
