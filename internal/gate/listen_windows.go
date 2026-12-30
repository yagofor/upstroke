package gate

import (
	"crypto/rand"
	"encoding/hex"
	"net"
	"time"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"

	"github.com/yagofor/upstroke/internal/brand"
)

// listen opens a named pipe that only this Windows user may use. The random
// name and winio's first-instance flag keep others from taking its place.
func listen() (net.Listener, string, error) {
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, "", err
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	name := `\\.\pipe\` + brand.ID + "-" + hex.EncodeToString(b)
	ln, err := winio.ListenPipe(name, &winio.PipeConfig{SecurityDescriptor: "D:P(A;;GA;;;" + u.User.Sid.String() + ")"})
	return ln, name, err
}

func dial(address string) (net.Conn, error) {
	t := 5 * time.Second
	return winio.DialPipe(address, &t)
}
