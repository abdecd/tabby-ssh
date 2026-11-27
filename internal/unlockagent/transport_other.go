//go:build !linux && !darwin && !windows

package unlockagent

import (
	"context"
	"errors"
	"net"
	"os/exec"
)

var errUnsupported = errors.New("unlock agent: unsupported operating system")

func dialAgent(context.Context) (net.Conn, error) { return nil, errUnsupported }
func listenAgent() (net.Listener, error)          { return nil, errUnsupported }
func verifyClient(net.Conn) error                 { return errUnsupported }
func isDisconnected(error) bool                   { return false }
func configureChild(*exec.Cmd)                    {}

func protectMemory() error { return errUnsupported }
