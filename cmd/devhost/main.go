// The development host shows the page in an ordinary browser, on any system.
// It listens on this computer only and is never part of a release.
package main

import (
	"context"
	"crypto/rand"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"

	"github.com/yagofor/upstroke/internal/api"
	"github.com/yagofor/upstroke/internal/core"
	"github.com/yagofor/upstroke/internal/gate"
	"github.com/yagofor/upstroke/internal/window"
)

type host struct {
	mu   sync.Mutex
	subs map[chan []byte]bool
}

func (h *host) Emit(event string, data any) {
	b := core.Event(event, data)
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.subs {
		select {
		case c <- b:
		default:
		}
	}
}
func (h *host) OpenURL(u string) error            { log.Println("open", u); return nil }
func (h *host) Ready()                            { log.Println("ready") }
func (h *host) Hide()                             { log.Println("hide") }
func (h *host) Shape(s string)                    { log.Println("shape", s) }
func (h *host) OpenStudio() error                 { return nil }
func (h *host) CloseStudio(context.Context) error { return nil }
func (h *host) Notify(s string)                   { log.Println("notify", s) }
func (h *host) Copy(s string) error               { log.Println("copy", len(s)); return nil }
func (h *host) Uninstall() error                  { log.Println("uninstall"); return nil }
func (h *host) Drag(string)                       {}
func (h *host) Quit()                             { log.Println("quit") }
func (h *host) Restart() error                    { log.Println("restart"); return nil }
func (h *host) ButtonMoved()                      {}

const script = `export function connect(receive) {
  new EventSource("/events").onmessage = (e) => receive(e.data);
  return async (body) => receive(await (await fetch("/call", { method: "POST", body, headers: { "X-Dev": "1" } })).text());
}`

func main() {
	if len(os.Args) > 1 && os.Args[1] == "bridge" {
		if err := gate.Bridge(os.Getenv("APP_GATE_ADDRESS"), os.Getenv("APP_GATE_TOKEN"), os.Stdin, os.Stdout); err != nil {
			os.Exit(1)
		}
		return
	}
	version := flag.String("version", ".", "folder with the MCP server program")
	pages := flag.String("ui", "ui", "folder of the page")
	address := flag.String("listen", "127.0.0.1:0", "address")
	flag.Parse()
	h := &host{subs: map[chan []byte]bool{}}
	dir, err := filepath.Abs(*version)
	if err != nil {
		log.Fatal(err)
	}
	c, err := core.Start(h, dir)
	if err != nil {
		log.Fatal(err)
	}
	defer c.Stop()
	ln, err := net.Listen("tcp", *address)
	if err != nil {
		log.Fatal(err)
	}
	// Other pages in the same browser must not reach this port: a secret
	// cookie, set by the address that is printed here, is required.
	secret := rand.Text()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /start/{secret}", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("secret") == secret {
			http.SetCookie(w, &http.Cookie{Name: "dev", Value: secret, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
		}
		w.Header().Set("Content-Type", "text/html")
		// A page of our own, so that the strict cookie is sent with the next request.
		fmt.Fprint(w, `<meta http-equiv="refresh" content="0;url=/">`)
	})
	mine := func(f http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if k, err := r.Cookie("dev"); err != nil || k.Value != secret || r.Host != ln.Addr().String() {
				http.Error(w, "open the printed address", http.StatusForbidden)
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			f(w, r)
		}
	}
	mux.HandleFunc("POST /call", mine(func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, api.MaxRequest))
		if err != nil || r.Header.Get("X-Dev") == "" {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		out, err := c.Handle(b)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		_, _ = w.Write(out)
	}))
	mux.HandleFunc("GET /events", mine(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		ch := make(chan []byte, 1000)
		h.mu.Lock()
		h.subs[ch] = true
		h.mu.Unlock()
		defer func() { h.mu.Lock(); delete(h.subs, ch); h.mu.Unlock() }()
		w.(http.Flusher).Flush()
		for {
			select {
			case b := <-ch:
				fmt.Fprintf(w, "data: %s\n\n", b)
				w.(http.Flusher).Flush()
			case <-r.Context().Done():
				return
			}
		}
	}))
	mux.HandleFunc("GET /dev.js", mine(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", window.MIME("dev.js"))
		fmt.Fprint(w, script)
	}))
	files := http.FileServer(http.Dir(*pages))
	mux.HandleFunc("GET /", mine(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", window.Policy+"; connect-src 'self'")
		files.ServeHTTP(w, r)
	}))
	fmt.Printf("http://%s/start/%s\n", ln.Addr(), secret)
	log.Fatal(http.Serve(ln, mux))
}
