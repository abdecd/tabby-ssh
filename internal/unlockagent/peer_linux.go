package unlockagent

import "golang.org/x/sys/unix"

const systemTempDir = "/tmp"

func peerUID(fd int) (uint32, error) {
	cred, err := unix.GetsockoptUcred(fd, unix.SOL_SOCKET, unix.SO_PEERCRED)
	if err != nil {
		return 0, err
	}
	return cred.Uid, nil
}

// Linux can pipe dumps to a system collector even with RLIMIT_CORE=0.
func protectMemory() error { return unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0) }
