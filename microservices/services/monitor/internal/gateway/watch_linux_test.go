//go:build linux

package gateway

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

// Traefik v3.7 watches the provider root, not nested directories. Updating a
// policy must notify that parent without granting monitor access to its files.
func TestAtomicWriteNotifiesParentDirectoryWatcher(t *testing.T) {
	parent := t.TempDir()
	dir := filepath.Join(parent, "gateway")
	if err := atomicWrite(dir, []byte("{}")); err != nil {
		t.Fatal(err)
	}
	fd, err := unix.InotifyInit1(unix.IN_NONBLOCK | unix.IN_CLOEXEC)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	if _, err = unix.InotifyAddWatch(fd, parent, unix.IN_ATTRIB|unix.IN_CREATE|unix.IN_MOVED_TO|unix.IN_MODIFY); err != nil {
		t.Fatal(err)
	}
	data := []byte(`{"http":{"routers":{"probe":{"service":"probe@docker"}}}}`)
	if err := atomicWrite(dir, data); err != nil {
		t.Fatal(err)
	}
	fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
	if n, err := unix.Poll(fds, 1000); err != nil || n == 0 {
		t.Fatalf("provider root received no notification after nested policy write: n=%d err=%v", n, err)
	}
	actual, err := os.ReadFile(filepath.Join(dir, "gateway-policies.yaml"))
	if err != nil || string(actual) != string(data) {
		t.Fatalf("published file mismatch: %q %v", actual, err)
	}
}
