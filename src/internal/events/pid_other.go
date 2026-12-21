//go:build !linux

package events

import (
	"context"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func readProcInfo(pid int) (procInfo, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ps", "-o", "ppid=,comm=,args=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return procInfo{}, false
	}
	line := strings.TrimSpace(string(out))
	if line == "" {
		return procInfo{}, false
	}
	fields := strings.Fields(line)
	if len(fields) < 2 {
		return procInfo{}, false
	}
	ppid, err := strconv.Atoi(fields[0])
	if err != nil {
		return procInfo{}, false
	}
	comm := filepath.Base(fields[1])
	var cmdline []string
	if len(fields) > 2 {
		cmdline = fields[2:]
	}
	return procInfo{ppid: ppid, comm: comm, cmdline: cmdline}, true
}
