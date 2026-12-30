package bridge

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"
)

// LockName is the file that programs lock, in each of the two script folders,
// while they use the request and answer files there.
const LockName = "upstroke.lock"

// ErrCodeBusy means that another program used the bridge all the time, and that
// nothing was sent to FL Studio.
const ErrCodeBusy = "bridge_busy"

var errLocked = errors.New("locked")

// lock keeps other programs that use the bridge out of dir until unlock is called.
// The system frees the lock when a program ends, however it ends, so the file
// itself means nothing and can stay.
func lock(ctx context.Context, dir string, limit time.Duration) (unlock func(), err error) {
	if _, err := os.Stat(dir); err != nil {
		return nil, &Error{"script_missing", ""}
	}
	for begin := time.Now(); ; {
		f, err := os.OpenFile(filepath.Join(dir, LockName), os.O_RDWR|os.O_CREATE, 0o600)
		if err == nil {
			if err = tryLock(f); err == nil {
				return func() { f.Close() }, nil
			}
			f.Close()
		}
		if time.Since(begin) > limit {
			if errors.Is(err, errLocked) {
				return nil, &Error{ErrCodeBusy, "another program is using the connection to FL Studio; nothing was changed, so try again"}
			}
			return nil, &Error{"folder_not_writable", ""}
		}
		select {
		case <-ctx.Done():
			return nil, &Error{"cancelled", "nothing was sent to FL Studio"}
		case <-time.After(4 * time.Millisecond):
		}
	}
}
