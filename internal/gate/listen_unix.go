//go:build !windows

package gate

import (
	"net"
	"os"
	"path/filepath"
	"time"
)

func listen() (net.Listener, string, error) {
	dir, err := os.MkdirTemp("", "gate") // created for this user only
	if err != nil {
		return nil, "", err
	}
	p := filepath.Join(dir, "s")
	ln, err := net.Listen("unix", p)
	return ln, p, err
}

func dial(address string) (net.Conn, error) { return net.DialTimeout("unix", address, 5*time.Second) }
