// Package unlockagent caches Tabby unlock passphrases in a short-lived local
// process. It doesn't open Tabby configuration files or persist passphrases.
package unlockagent

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// Command is the private subcommand the executable must dispatch to Run.
const Command = "__tabby_unlock_agent"

// DefaultTTL is also the default used by agents predating per-entry TTLs.
const DefaultTTL = 30 * time.Minute

// ErrMiss means no unexpired passphrase is cached for this configuration.
var ErrMiss = errors.New("unlock agent: cache miss")

var (
	errAbsent  = errors.New("unlock agent: endpoint absent")
	errRunning = errors.New("unlock agent: another listener is running")
	errClosing = errors.New("unlock agent: listener is shutting down")
	errPeer    = errors.New("unlock agent: unexpected peer identity")
	errUnsafe  = errors.New("unlock agent: unsafe local endpoint")
	errProto   = errors.New("unlock agent: invalid IPC message")
)

const (
	maxPassphrase = 64 * 1024
	maxEntries    = 64
	maxWorkers    = 16
	dialTimeout   = 100 * time.Millisecond
	ioTimeout     = 300 * time.Millisecond
	serverTimeout = 500 * time.Millisecond
	startTimeout  = time.Second
	startRetry    = 20 * time.Millisecond
	emptyGrace    = 2 * time.Second
)

type cacheKey = [sha256.Size]byte

func configKey(configPath string) (cacheKey, error) {
	if configPath == "" {
		return cacheKey{}, errors.New("unlock agent: empty configuration path")
	}
	path, err := filepath.Abs(configPath)
	if err != nil {
		return cacheKey{}, fmt.Errorf("unlock agent: resolve configuration path: %w", err)
	}
	// Deliberately don't open or resolve symlinks in the config path.
	return sha256.Sum256([]byte(path)), nil
}

// Lookup returns a caller-owned copy of the cached passphrase. It does not
// start an agent or extend the entry's TTL. The caller may clear the result.
func Lookup(configPath string) ([]byte, error) {
	key, err := configKey(configPath)
	if err != nil {
		return nil, err
	}
	result, err := exchange(context.Background(), opLookup, key, nil, 0)
	if errors.Is(err, errAbsent) || errors.Is(err, errClosing) {
		return nil, ErrMiss
	}
	return result, err
}

// Store saves or replaces a passphrase, starting an agent if necessary. A
// successful store starts a new fixed TTL; the caller retains its input slice.
func Store(configPath string, passphrase []byte, ttl time.Duration) error {
	if ttl <= 0 {
		return errors.New("unlock agent: TTL must be positive")
	}
	key, err := configKey(configPath)
	if err != nil {
		return err
	}
	if len(passphrase) > maxPassphrase {
		return errors.New("unlock agent: passphrase too large")
	}

	op := byte(opStoreTTL)
	if ttl == DefaultTTL {
		// An agent from an earlier tssh version may still be running. The
		// original opcode is safe for the original, fixed default duration.
		op = opStore
	}
	ctx, cancel := context.WithTimeout(context.Background(), startTimeout)
	defer cancel()
	var childDone <-chan struct{}
	starts := 0
	for {
		_, err = exchange(ctx, op, key, passphrase, ttl)
		if err == nil {
			return nil
		}
		switch {
		case errors.Is(err, errAbsent):
			if childDone != nil {
				select {
				case <-childDone:
					childDone = nil
				default:
				}
			}
			if childDone == nil && starts < 2 {
				childDone, err = startAgent()
				if err != nil {
					return err
				}
				starts++
			}
		case errors.Is(err, errClosing), errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF),
			isDisconnected(err), errors.Is(err, context.DeadlineExceeded):
			// A listener may exit just after we connect to an empty cache.
			// Retry while bounded, but spawn only on positive evidence of absence.
		default:
			if op == opStoreTTL && errors.Is(err, errProto) {
				return errors.New("unlock agent does not accept a custom TTL; if upgrading, clear old entries with tssh -k or let the old agent expire, then retry")
			}
			return err
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("unlock agent: wait for listener: %w", ctx.Err())
		case <-time.After(startRetry):
		}
	}
}

// Invalidate removes a cached passphrase. It is safe to call when the agent or
// entry doesn't exist, and does not start an agent.
func Invalidate(configPath string) error {
	key, err := configKey(configPath)
	if err != nil {
		return err
	}
	_, err = exchange(context.Background(), opInvalidate, key, nil, 0)
	if errors.Is(err, errAbsent) || errors.Is(err, errClosing) {
		return nil
	}
	return err
}

func startAgent() (<-chan struct{}, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("unlock agent: locate executable: %w", err)
	}
	cmd := exec.Command(exe, Command)
	configureChild(cmd)
	// Leave all stdio on the null device. The child gets no secret in its
	// argv or environment; all passphrases travel only over authenticated IPC.
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("unlock agent: start: %w", err)
	}
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait() // reap a competing child that exits right away
		close(done)
	}()
	return done, nil
}

func exchange(ctx context.Context, op byte, key cacheKey, payload []byte, ttl time.Duration) ([]byte, error) {
	dialCtx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	conn, err := dialAgent(dialCtx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	deadline := time.Now().Add(ioTimeout)
	if limit, ok := ctx.Deadline(); ok && limit.Before(deadline) {
		deadline = limit
	}
	if err := conn.SetDeadline(deadline); err != nil {
		return nil, err
	}
	return roundTrip(conn, op, key, payload, ttl)
}

// Run serves the in-memory cache until it stays empty for a short grace
// period, or returns immediately if a peer won startup.
func Run() error {
	if err := protectMemory(); err != nil {
		return fmt.Errorf("unlock agent: disable process dumps: %w", err)
	}
	listener, err := listenAgent()
	if errors.Is(err, errRunning) {
		return nil
	}
	if err != nil {
		return err
	}
	return serve(listener, emptyGrace)
}
