//go:build linux

package events

import (
	"bytes"
	"fmt"
	"os"
	"strconv"
	"strings"
)

func readProcInfo(pid int) (procInfo, bool) {
	statBytes, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return procInfo{}, false
	}
	ppid, comm, ok := parseProcStat(string(statBytes))
	if !ok {
		return procInfo{}, false
	}
	cmdlineBytes, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	var cmdline []string
	if err == nil && len(cmdlineBytes) > 0 {
		for _, part := range bytes.Split(cmdlineBytes, []byte{0}) {
			if len(part) > 0 {
				cmdline = append(cmdline, string(part))
			}
		}
	}
	return procInfo{ppid: ppid, comm: comm, cmdline: cmdline}, true
}

// parseProcStat parses `<pid> (<comm>) <state> <ppid> ...` from /proc/<pid>/stat,
// handling spaces and parentheses inside (<comm>).
func parseProcStat(stat string) (ppid int, comm string, ok bool) {
	open := strings.IndexByte(stat, '(')
	close := strings.LastIndexByte(stat, ')')
	if open < 0 || close <= open {
		return 0, "", false
	}
	comm = stat[open+1 : close]
	fields := strings.Fields(stat[close+1:])
	if len(fields) < 2 {
		return 0, "", false
	}
	parsed, err := strconv.Atoi(fields[1])
	if err != nil {
		return 0, "", false
	}
	return parsed, comm, true
}
