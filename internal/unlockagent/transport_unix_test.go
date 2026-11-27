//go:build linux || darwin

package unlockagent

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// Use a short, canonical temp directory so test names cannot make the unix
// socket path overflow and macOS /tmp's symlink isn't mistaken for our socket.
func testRuntime(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp(systemTempDir, "tua-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	t.Setenv("XDG_RUNTIME_DIR", dir)
	return filepath.Join(dir, unixDirectory)
}

func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == Command {
		if err := Run(); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestLazyStartConcurrentStaleAndRestart(t *testing.T) {
	dir := testRuntime(t)
	paths := []string{"synthetic-profile-1", "synthetic-profile-2", "synthetic-profile-3"}
	if _, err := Lookup(paths[0]); !errors.Is(err, ErrMiss) {
		t.Fatalf("cold lookup: %v", err)
	}
	if err := Invalidate(paths[0]); err != nil {
		t.Fatalf("cold invalidate: %v", err)
	}
	if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cold lookup/invalidate created the runtime directory: %v", err)
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, unixSocket)
	stale, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	stale.SetUnlinkOnClose(false)
	if err := stale.Close(); err != nil {
		t.Fatal(err)
	}

	start := make(chan struct{})
	var wg sync.WaitGroup
	for i, profile := range paths {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if err := Store(profile, []byte{0, byte(i), 0xff}, 500*time.Millisecond); err != nil {
				t.Errorf("concurrent store %d: %v", i, err)
			}
		}()
	}
	close(start)
	wg.Wait()
	for i, profile := range paths {
		value, err := Lookup(profile)
		if err != nil || !bytes.Equal(value, []byte{0, byte(i), 0xff}) {
			t.Fatalf("lookup %d returned wrong result: %v", i, err)
		}
	}
	if err := Invalidate(paths[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := Lookup(paths[0]); !errors.Is(err, ErrMiss) {
		t.Fatalf("invalidated lookup: %v", err)
	}
	if err := Store(paths[0], nil, 500*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if v, err := Lookup(paths[0]); err != nil || v == nil || len(v) != 0 {
		t.Fatalf("empty passphrase confused with miss: %v", err)
	}
	waitMissing(t, path)
	if _, err := Lookup(paths[1]); !errors.Is(err, ErrMiss) {
		t.Fatalf("lookup after expiry and exit: %v", err)
	}
	if err := Store(paths[1], []byte{0x42}, 500*time.Millisecond); err != nil {
		t.Fatalf("restart after expiry: %v", err)
	}
	if value, err := Lookup(paths[1]); err != nil || !bytes.Equal(value, []byte{0x42}) {
		t.Fatalf("lookup after restart failed: %v", err)
	}
	waitMissing(t, path)
}

func waitMissing(t *testing.T, path string) {
	t.Helper()
	for until := time.Now().Add(5 * time.Second); time.Now().Before(until); {
		_, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("listener didn't exit and remove the socket")
}

func TestUnixPermissionsAndExclusiveLock(t *testing.T) {
	dir := testRuntime(t)
	l, err := listenUnix(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	for path, want := range map[string]os.FileMode{
		dir: os.ModeDir | 0700, filepath.Join(dir, unixSocket): os.ModeSocket | 0600,
		filepath.Join(dir, unixLock): 0600,
	} {
		st, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		if st.Mode() != want {
			t.Fatalf("%s mode %v, want %v", filepath.Base(path), st.Mode(), want)
		}
	}
	if other, err := listenUnix(dir); !errors.Is(err, errRunning) {
		if other != nil {
			_ = other.Close()
		}
		t.Fatalf("competing listener: %v", err)
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	newListener, err := listenUnix(dir)
	if err != nil {
		t.Fatalf("old listener did not release endpoint: %v", err)
	}
	defer func() { _ = newListener.Close() }()
	_ = l.Close()
	if _, err := os.Lstat(filepath.Join(dir, unixSocket)); err != nil {
		t.Fatalf("second close removed the replacement endpoint: %v", err)
	}
}

func TestUnixRejectsUnsafeEndpoint(t *testing.T) {
	for _, name := range []string{"insecure directory", "symlink directory", "symlink socket", "plain socket path", "symlink lock"} {
		t.Run(name, func(t *testing.T) {
			dir := testRuntime(t)
			target := filepath.Join(filepath.Dir(dir), "target")
			if err := os.WriteFile(target, []byte("sentinel"), 0600); err != nil {
				t.Fatal(err)
			}
			if name == "symlink directory" {
				if err := os.Symlink(filepath.Dir(dir), dir); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.Mkdir(dir, 0700); err != nil {
					t.Fatal(err)
				}
				var err error
				switch name {
				case "insecure directory":
					err = os.Chmod(dir, 0755)
				case "symlink socket":
					err = os.Symlink(target, filepath.Join(dir, unixSocket))
				case "plain socket path":
					err = os.WriteFile(filepath.Join(dir, unixSocket), []byte("sentinel"), 0600)
				case "symlink lock":
					err = os.Symlink(target, filepath.Join(dir, unixLock))
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			if l, err := listenAgent(); err == nil {
				_ = l.Close()
				t.Fatal("listening on an unsafe endpoint was allowed")
			}
			if name != "symlink lock" {
				if _, err := Lookup("synthetic"); !errors.Is(err, errUnsafe) {
					t.Fatalf("lookup did not refuse unsafe endpoint: %v", err)
				}
			}
			if got, err := os.ReadFile(target); err != nil || string(got) != "sentinel" {
				t.Fatalf("unrelated file was modified: %v", err)
			}
		})
	}
}

func TestUnixMalformedAndStalledRequests(t *testing.T) {
	dir := testRuntime(t)
	listener, err := listenUnix(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = listener.Close() }()
	done := make(chan error, 1)
	go func() { done <- serve(listener, 100*time.Millisecond) }()
	ctx := context.Background()
	stalled, err := dialUnix(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stalled.Close() }()
	malformed, err := dialUnix(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = malformed.Close() }()
	if err := malformed.SetDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	var header [requestSize]byte
	copy(header[:], magic)
	header[4] = opStore
	binary.BigEndian.PutUint32(header[requestSize-4:], maxPassphrase+1)
	if err := writeAll(malformed, header[:]); err != nil {
		t.Fatal(err)
	}
	var response [responseSize]byte
	if _, err := io.ReadFull(malformed, response[:]); err != nil || response[4] != statusBad {
		t.Fatalf("oversized request not rejected: %v", err)
	}
	acknowledge(malformed)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("an incomplete request blocked shutdown")
	}
}

func TestUnixClientRequestDeadline(t *testing.T) {
	dir := testRuntime(t)
	l, err := listenUnix(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	got := make(chan net.Conn, 1)
	go func() { conn, _ := l.Accept(); got <- conn }()
	_, err = Lookup("synthetic")
	var ne net.Error
	if !errors.As(err, &ne) || !ne.Timeout() {
		t.Fatalf("silent server didn't time out: %v", err)
	}
	if c := <-got; c != nil {
		_ = c.Close()
	}
}
