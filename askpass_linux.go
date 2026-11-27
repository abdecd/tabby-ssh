package main

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

const sshAskpassTempDir = "/tmp"

func sshAskpassPeer(fd int) (pid int, uid uint32, err error) {
	cred, err := unix.GetsockoptUcred(fd, unix.SOL_SOCKET, unix.SO_PEERCRED)
	if err != nil {
		return 0, 0, err
	}
	return int(cred.Pid), cred.Uid, nil
}

func sshAskpassParent(pid int) (int, error) {
	stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return 0, err
	}
	// The executable comm field is parenthesized and can itself contain
	// whitespace and parentheses. State and PPID are directly after it.
	end := strings.LastIndexByte(string(stat), ')')
	if end < 0 {
		return 0, errors.New("cannot establish SSH askpass process ancestry")
	}
	fields := strings.Fields(string(stat[end+1:]))
	if len(fields) < 2 {
		return 0, errors.New("cannot establish SSH askpass process ancestry")
	}
	return strconv.Atoi(fields[1])
}

// Compare the running executables' device and inode with the pinned SSH
// and launcher binaries. /proc/<pid>/exe uses the kernel's executable reference,
// rather than argv[0], symlink text, or the mutable process name.
func sshAskpassSCPExecutableCheck(sshPath string) (func(sshPID, helperPID int) bool, error) {
	ssh, err := os.Stat(sshPath)
	if err != nil {
		return nil, fmt.Errorf("cannot identify OpenSSH ssh executable: %w", err)
	}
	helper, err := os.Stat("/proc/self/exe")
	if err != nil {
		return nil, fmt.Errorf("cannot identify running SSH askpass executable: %w", err)
	}
	matches := func(pid int, target os.FileInfo) bool {
		exe, err := os.Stat("/proc/" + strconv.Itoa(pid) + "/exe")
		return err == nil && os.SameFile(exe, target)
	}
	return func(sshPID, helperPID int) bool {
		return matches(sshPID, ssh) && matches(helperPID, helper)
	}, nil
}
