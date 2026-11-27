package main

import (
	"errors"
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
