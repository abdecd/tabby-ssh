package main

import "golang.org/x/sys/unix"

const sshAskpassTempDir = "/private/tmp"

func sshAskpassPeer(fd int) (pid int, uid uint32, err error) {
	cred, err := unix.GetsockoptXucred(fd, unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
	if err != nil {
		return 0, 0, err
	}
	pid, err = unix.GetsockoptInt(fd, unix.SOL_LOCAL, unix.LOCAL_PEERPID)
	return pid, cred.Uid, err
}

func sshAskpassParent(pid int) (int, error) {
	proc, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		return 0, err
	}
	return int(proc.Eproc.Ppid), nil
}
