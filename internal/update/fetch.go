package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/yagofor/upstroke/internal/brand"
)

// More errors that the interface explains.
var (
	ErrOffline  = errors.New("offline")
	ErrNone     = errors.New("no_release")
	ErrServer   = errors.New("server_error")
	ErrHost     = errors.New("unexpected_host")
	ErrDamaged  = errors.New("damaged_download")
	ErrDiskFull = errors.New("disk_full")
	ErrBusy     = errors.New("busy")
)

// Source is where releases are read from.
type Source struct {
	Base   string // https://github.com/owner/name
	Hosts  map[string]bool
	Client *http.Client
}

// GitHub returns the source for the project's repository. It uses the plain
// release addresses rather than the API, which limits anonymous use.
func GitHub(owner, name string) *Source {
	s := &Source{Base: "https://github.com/" + owner + "/" + name, Hosts: map[string]bool{
		"github.com": true, "objects.githubusercontent.com": true, "release-assets.githubusercontent.com": true}}
	s.Client = &http.Client{
		Transport: &http.Transport{Proxy: http.ProxyFromEnvironment, ForceAttemptHTTP2: true,
			DialContext:         (&net.Dialer{Timeout: 15 * time.Second}).DialContext,
			TLSHandshakeTimeout: 15 * time.Second, ResponseHeaderTimeout: 30 * time.Second},
	}
	s.Client.CheckRedirect = s.redirect
	return s
}

func (s *Source) redirect(r *http.Request, via []*http.Request) error {
	if len(via) > 5 || s.allowed(r.URL) != nil {
		return ErrHost
	}
	return nil
}

func (s *Source) allowed(u *url.URL) error {
	if u.Scheme != "https" || !s.Hosts[u.Host] || u.User != nil {
		return ErrHost
	}
	return nil
}

// address is where the newest release.json of a channel is: stable releases use
// GitHub's "latest", test versions one fixed tag that is moved forward.
func (s *Source) address(channel, file string) string {
	if channel == "test" {
		return s.Base + "/releases/download/test/" + file
	}
	return s.Base + "/releases/latest/download/" + file
}

// numbered is where the files of one version stay, also after a newer one.
func (s *Source) numbered(version, file string) string {
	return s.Base + "/releases/download/v" + version + "/" + file
}

func (s *Source) get(ctx context.Context, addr string, from int64) (*http.Response, error) {
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, addr, nil)
	if err != nil {
		return nil, err
	}
	if err := s.allowed(r.URL); err != nil {
		return nil, err
	}
	r.Header.Set("User-Agent", brand.ID+"/"+brand.Version)
	r.Header.Set("Accept", "application/octet-stream")
	if from > 0 {
		r.Header.Set("Range", fmt.Sprintf("bytes=%d-", from))
	}
	res, err := s.Client.Do(r)
	if err != nil {
		switch {
		case ctx.Err() != nil:
			return nil, ctx.Err()
		case errors.Is(err, ErrHost):
			return nil, ErrHost
		}
		return nil, fmt.Errorf("%w: %v", ErrOffline, err)
	}
	switch res.StatusCode {
	case http.StatusOK, http.StatusPartialContent:
		return res, nil
	}
	res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return nil, ErrNone
	}
	return nil, fmt.Errorf("%w: %d", ErrServer, res.StatusCode)
}

func (s *Source) small(ctx context.Context, addr string) ([]byte, error) {
	res, err := s.get(ctx, addr, 0)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 256<<10))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrOffline, err)
	}
	return b, nil
}

// Latest reads the newest release of a channel.
func (s *Source) Latest(ctx context.Context, channel string, keys []string) (*Manifest, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	m, err := s.small(ctx, s.address(channel, "release.json"))
	if err != nil {
		return nil, err
	}
	sig, err := s.small(ctx, s.address(channel, "release.json.sig"))
	if err != nil {
		return nil, err
	}
	r, err := Open(brand.ID, keys, m, sig)
	if err != nil {
		return nil, err
	}
	if r.Channel != channel {
		return nil, ErrManifest
	}
	return r, nil
}

// Download fetches a package into dir and returns its path once its size and
// SHA-256 are right. An interrupted download continues where it stopped.
func (s *Source) Download(ctx context.Context, m *Manifest, p Package, dir string, progress func(done, total int64)) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(dir, p.SHA256[:16]+".zip")
	if sum(path) == p.SHA256 {
		return path, nil
	}
	part := path + ".part"
	var err error
	for try := 0; try < 4; try++ {
		if try > 0 {
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-time.After(time.Duration(try*try) * time.Second):
			}
		}
		if err = s.fetch(ctx, s.numbered(m.Version, p.File), p.Size, part, progress); err == nil || !errors.Is(err, ErrOffline) {
			break
		}
	}
	if err != nil {
		return "", err
	}
	if sum(part) != p.SHA256 {
		os.Remove(part)
		return "", ErrDamaged
	}
	os.Remove(path)
	return path, os.Rename(part, path)
}

func (s *Source) fetch(ctx context.Context, addr string, size int64, part string, progress func(int64, int64)) error {
	var have int64
	if fi, err := os.Stat(part); err == nil {
		have = fi.Size()
	}
	if have > size {
		os.Remove(part)
		have = 0
	}
	if have == size {
		return nil
	}
	res, err := s.get(ctx, addr, have)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	flags := os.O_CREATE | os.O_WRONLY | os.O_APPEND
	if res.StatusCode == http.StatusOK { // the server sent it from the start
		have, flags = 0, os.O_CREATE|os.O_WRONLY|os.O_TRUNC
	}
	f, err := os.OpenFile(part, flags, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	buf := make([]byte, 128<<10)
	for {
		n, rerr := res.Body.Read(buf)
		if n > 0 {
			if have += int64(n); have > size {
				return ErrDamaged
			}
			if _, err := f.Write(buf[:n]); err != nil {
				if noSpace(err) {
					return ErrDiskFull
				}
				return err
			}
			if progress != nil {
				progress(have, size)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("%w: %v", ErrOffline, rerr)
		}
	}
	if have < size {
		return fmt.Errorf("%w: short download", ErrOffline)
	}
	return f.Sync()
}

func noSpace(err error) bool {
	l := strings.ToLower(err.Error())
	return strings.Contains(l, "no space") || strings.Contains(l, "not enough space")
}

func sum(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
}

func removeAll(dir string) { _ = os.RemoveAll(dir) }
