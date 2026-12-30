package window

import (
	"os"
	"testing"
	"testing/fstest"
	"time"

	"github.com/yagofor/upstroke/internal/settings"
)

// A page that tries to leave or to open a window stays where it is.
func TestPageStays(t *testing.T) {
	if os.Getenv("GITHUB_ACTIONS") == "" {
		t.Skip("opens a window")
	}
	data, err := os.MkdirTemp("", "page-") // WebView2 lets go of its files only after the test
	if err != nil {
		t.Fatal(err)
	}
	said := make(chan string, 10)
	w, err := New(Config{
		Data: data,
		Files: fstest.MapFS{"index.html": {Data: []byte(`<!doctype html><script src="app.js"></script>`)}, "app.js": {Data: []byte(`
			const tell = (m) => chrome.webview.postMessage(m);
			tell("began");
			window.open("https://example.com/a");
			location.href = "https://example.com/b";
			setTimeout(() => tell("stayed"), 2000);`)}},
		Request: func(m []byte) ([]byte, error) { said <- string(m); return []byte("{}"), nil },
		Button:  func() settings.Button { return settings.Default().Button },
		Moved:   func(settings.Button) {}, Studio: func(bool) {},
		Fatal: func(err error) { said <- "failed: " + err.Error() },
	})
	if err != nil {
		t.Fatal(err)
	}
	w.Show()
	go func() {
		defer w.Quit()
		for _, want := range []string{"began", "stayed"} {
			select {
			case got := <-said:
				if got != want {
					t.Errorf("%q, want %q", got, want)
				}
			case <-time.After(40 * time.Second):
				t.Errorf("%q did not come", want)
				return
			}
		}
	}()
	w.Run()
}
