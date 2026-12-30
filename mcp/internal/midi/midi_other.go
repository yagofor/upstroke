//go:build !windows

package midi

// Listening is always false here.
func Listening() bool { return false }

func Inputs() []string            { return nil }
func Outputs() []string           { return nil }
func Waker(port string) *WakePort { return &WakePort{} }

type WakePort struct{}

func (*WakePort) Wake() error { return ErrUnsupported }
func (*WakePort) Close()      {}
