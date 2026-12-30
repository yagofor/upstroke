package bridge

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// TestMain lets the test program play another program that holds the lock.
func TestMain(m *testing.M) {
	if dir := os.Getenv("UPSTROKE_TEST_HOLD"); dir != "" {
		if _, err := lock(context.Background(), dir, 0); err != nil {
			os.Exit(1)
		}
		fmt.Println("held")
		time.Sleep(time.Minute)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestOtherProgramHoldsTheBridge(t *testing.T) {
	dir := t.TempDir()
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), "UPSTROKE_TEST_HOLD="+dir)
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Wait()
	defer cmd.Process.Kill()
	if line, _ := bufio.NewReader(out).ReadString('\n'); line == "" {
		t.Fatal("the other program did not get the lock")
	}

	ctx := context.Background()
	c := &Client{Dir: dir, Timeout: 100 * time.Millisecond}
	c.answered = time.Now() // so that the change itself meets the lock
	if _, err := c.Do(ctx, "", 0, nil, []Call{C("mixer.setTrackPan", 1, 0)}); Code(err) != ErrCodeBusy {
		t.Error("a change that was not sent must say so:", err)
	}
	short, stop := context.WithTimeout(ctx, 20*time.Millisecond)
	defer stop()
	if _, err := c.Do(short, "", 0, nil, []Call{C("mixer.setTrackPan", 1, 0)}); Code(err) != "cancelled" {
		t.Error("a change that was not sent must not count as unknown:", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "request.json")); err == nil {
		t.Error("a request was written without the lock")
	}

	cmd.Process.Kill()
	unlock, err := lock(ctx, dir, 5*time.Second)
	if err != nil {
		t.Fatal("a program that died keeps the lock:", err)
	}
	unlock()
}
