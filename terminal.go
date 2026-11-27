package main

import (
	"os"
	"os/signal"
	"syscall"

	"golang.org/x/term"
)

// term.ReadPassword restores terminal settings on normal return. Restore them
// on an interrupt too, so cancelling the prompt doesn't leave echo disabled.
func readPassword(fd int) ([]byte, error) {
	state, err := term.GetState(fd)
	if err != nil {
		return nil, err
	}
	signals := make(chan os.Signal, 1)
	done := make(chan struct{})
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	defer func() {
		signal.Stop(signals)
		close(done)
	}()
	go func() {
		select {
		case sig := <-signals:
			_ = term.Restore(fd, state)
			if sig == syscall.SIGTERM {
				os.Exit(143)
			}
			os.Exit(130)
		case <-done:
		}
	}()
	return term.ReadPassword(fd)
}
