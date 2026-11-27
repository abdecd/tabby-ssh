package unlockagent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"testing"
	"time"
	"unsafe"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

func TestWindowsPipeRoundTrip(t *testing.T) {
	path, sid, err := pipeEndpoint()
	if err != nil {
		t.Fatal(err)
	}
	// Never connect to the real cache pipe.
	path = fmt.Sprintf("%s-test-%d-%d", path, os.Getpid(), time.Now().UnixNano())
	listener, err := listenWindows(path, sid)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = listener.Close() }()
	if duplicate, err := listenWindows(path, sid); err == nil {
		_ = duplicate.Close()
		t.Fatal("a duplicate pipe listener was allowed")
	}
	done := make(chan error, 1)
	go func() { done <- serve(listener, time.Second) }()

	exchange := func(op byte, key cacheKey, payload []byte) ([]byte, error) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		conn, err := dialWindows(ctx, path, sid)
		if err != nil {
			return nil, err
		}
		defer func() { _ = conn.Close() }()
		if err := conn.SetDeadline(time.Now().Add(time.Second)); err != nil {
			return nil, err
		}
		return roundTrip(conn, op, key, payload, time.Minute)
	}
	key := cacheKey{7}
	pass := bytes.Repeat([]byte{0, 0xff, 0x42, 0x17}, maxPassphrase/4)
	if _, err := exchange(opStoreTTL, key, pass); err != nil {
		t.Fatalf("authenticated store: %v", err)
	}
	if got, err := exchange(opLookup, key, nil); err != nil || !bytes.Equal(got, pass) {
		t.Fatalf("authenticated lookup: %v", err)
	}
	if _, err := exchange(opInvalidate, key, nil); err != nil {
		t.Fatalf("authenticated invalidate: %v", err)
	}
	if _, err := exchange(opLookup, key, nil); !errors.Is(err, ErrMiss) {
		t.Fatalf("invalidated entry: %v", err)
	}

	// Inspect the kernel object's ACL, not only our SDDL source.
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	conn, err := winio.DialPipeAccess(ctx, path, windows.FILE_READ_DATA|windows.READ_CONTROL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	pipe := windows.Handle(conn.(interface{ Fd() uintptr }).Fd())
	sd, err := windows.GetSecurityInfo(pipe, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	control, _, err := sd.Control()
	if err != nil || control&windows.SE_DACL_PROTECTED == 0 {
		t.Fatalf("pipe DACL is not protected: %v", err)
	}
	acl, _, err := sd.DACL()
	if err != nil || acl == nil || acl.AceCount != 1 {
		t.Fatalf("expected a single restricted DACL entry: %v", err)
	}
	var ace *windows.ACCESS_ALLOWED_ACE
	if err := windows.GetAce(acl, 0, &ace); err != nil || ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE ||
		!sid.Equals((*windows.SID)(unsafe.Pointer(&ace.SidStart))) {
		t.Fatalf("pipe DACL does not allow only the current SID: %v", err)
	}
	owner, _, err := sd.Owner()
	if err != nil || !sid.Equals(owner) {
		t.Fatalf("pipe owner isn't current SID: %v", err)
	}
	_ = conn.Close()
	select {
	case err := <-done:
		if err != nil && !errors.Is(err, net.ErrClosed) {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("idle listener did not exit")
	}
}
