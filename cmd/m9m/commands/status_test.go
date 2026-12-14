package commands

import (
	"net"
	"os"
	"path/filepath"
	"testing"
)

func TestServiceRunningFalseWithoutSocket(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "m9m.sock")
	t.Setenv("M9M_SOCKET", socket)

	if serviceRunning() {
		t.Fatal("expected serviceRunning to be false when no socket exists")
	}
	if _, err := os.Stat(socket); !os.IsNotExist(err) {
		t.Fatalf("checking status must not create the socket, stat err: %v", err)
	}
}

func TestServiceRunningTrueWhenSocketAccepts(t *testing.T) {
	// Unix socket paths are limited in length, so keep the directory short.
	dir, err := os.MkdirTemp("", "m9m")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s.sock")

	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Skipf("unix sockets not available: %v", err)
	}
	defer listener.Close()
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			conn.Close()
		}
	}()

	t.Setenv("M9M_SOCKET", socket)

	if !serviceRunning() {
		t.Fatal("expected serviceRunning to be true when the service socket accepts connections")
	}
}
