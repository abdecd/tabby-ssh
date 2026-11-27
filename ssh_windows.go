package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
)

func launchSSH(args []string) (int, error) {
	path, err := exec.LookPath("ssh.exe")
	if err != nil {
		return 1, errors.New("OpenSSH executable ssh.exe not found in PATH")
	}
	cmd := exec.Command(path, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	// The Windows console sends Ctrl+C to the child too. Keep the wrapper
	// around so OpenSSH can finish handling it and return its own status.
	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, os.Interrupt)
	defer signal.Stop(interrupt)
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exit.ExitCode(), nil
		}
		return 1, fmt.Errorf("cannot launch OpenSSH: %w", err)
	}
	return 0, nil
}
