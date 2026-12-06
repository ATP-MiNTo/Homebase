package proc

import (
	"bufio"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// PortHolder finds the process listening on TCP port through /proc. Best effort.
func PortHolder(port int) (Holder, bool) {
	inode := listenInode(port)
	if inode == "" {
		return Holder{}, false
	}
	target := "socket:[" + inode + "]"
	pids, _ := filepath.Glob("/proc/[0-9]*/fd")
	for _, fdDir := range pids {
		fds, err := os.ReadDir(fdDir)
		if err != nil {
			continue
		}
		for _, fd := range fds {
			if link, err := os.Readlink(filepath.Join(fdDir, fd.Name())); err == nil && link == target {
				pidDir := filepath.Dir(fdDir)
				pid, _ := strconv.Atoi(filepath.Base(pidDir))
				comm, _ := os.ReadFile(filepath.Join(pidDir, "comm")) //nolint:gosec // a /proc path
				return Holder{PID: pid, Name: strings.TrimSpace(string(comm))}, true
			}
		}
	}
	return Holder{}, false
}

func listenInode(port int) string {
	for _, table := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		f, err := os.Open(table) //nolint:gosec // fixed /proc paths
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			fields := strings.Fields(sc.Text())
			// local_address is fields[1] as ADDR:PORT in hex; st is fields[3]; inode fields[9].
			if len(fields) < 10 || fields[3] != "0A" {
				continue
			}
			_, hexPort, ok := strings.Cut(fields[1], ":")
			if p, err := strconv.ParseUint(hexPort, 16, 16); ok && err == nil && int(p) == port {
				_ = f.Close()
				return fields[9]
			}
		}
		_ = f.Close()
	}
	return ""
}
