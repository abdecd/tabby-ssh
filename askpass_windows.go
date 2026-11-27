package main

// Windows deliberately leaves manual fallback to the caller. Neither stdin
// nor an environment variable is a safe substitute for SSH_ASKPASS here.
func launchSSHWithPassword(_ []string, _ []byte) (int, error) {
	return 1, errSSHAskpassUnsupported
}

func sshAskpassHelper() (bool, int) { return false, 0 }
