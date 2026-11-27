//go:build linux || darwin

package main

import (
	"errors"
	"fmt"
	"os/exec"
	"syscall"
)

func launchSSH(args []string) (int, error) {
	path, err := exec.LookPath("ssh")
	if err != nil {
		return 1, errors.New("OpenSSH executable ssh not found in PATH")
	}
	if err := syscall.Exec(path, append([]string{"ssh"}, args...), syscall.Environ()); err != nil {
		return 1, fmt.Errorf("cannot launch OpenSSH: %w", err)
	}
	return 0, nil
}
