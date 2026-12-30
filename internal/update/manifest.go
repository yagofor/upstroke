// Package update finds, checks, downloads and installs new versions from the
// project's public GitHub releases.
//
// What protects the user:
//   - A release is only accepted with a signature by a key that is built into
//     this app. Someone who takes over the GitHub account cannot sign.
//   - The signature covers the version, the channel, the size and the SHA-256
//     of the package, so none of them can be swapped.
//   - Older or equal versions are never installed.
//   - Downloads come over HTTPS and only from GitHub's own hosts.
//   - A new version must report that it started well, otherwise the launcher
//     goes back to the previous one.
package update

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Manifest describes one release. It is published as release.json, next to
// release.json.sig.
type Manifest struct {
	Format    int                 `json:"format"` // 1
	App       string              `json:"app"`    // brand.ID, so that a key cannot be reused across apps
	Version   string              `json:"version"`
	Channel   string              `json:"channel"`
	Published time.Time           `json:"published"`
	Notes     map[string][]string `json:"notes"`    // by language: short lines
	Packages  map[string]Package  `json:"packages"` // by platform, such as "windows-amd64"
}

// Package is one downloadable archive.
type Package struct {
	File   string `json:"file"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// Errors that the interface explains.
var (
	ErrSignature = errors.New("bad_signature")
	ErrManifest  = errors.New("bad_manifest")
)

const maxPackage = 500 << 20

var (
	versionRE = regexp.MustCompile(`^(0|[1-9]\d{0,5})\.(0|[1-9]\d{0,5})\.(0|[1-9]\d{0,5})(?:-test\.([1-9]\d{0,5}))?$`)
	fileRE    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,120}\.zip$`)
	shaRE     = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// signedText keeps a release signature from being valid for anything else
// that the same key might ever sign.
func signedText(app string, manifest []byte) []byte {
	return append([]byte(app+" release v1\n"), manifest...)
}

// Sign returns the content of release.json.sig.
func Sign(key ed25519.PrivateKey, app string, manifest []byte) []byte {
	return []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(key, signedText(app, manifest))) + "\n")
}

// Open checks the signature first and only then reads the manifest.
func Open(app string, keys []string, manifest, sig []byte) (*Manifest, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(sig)))
	if err != nil || len(raw) != ed25519.SignatureSize {
		return nil, ErrSignature
	}
	good := false
	for _, k := range keys {
		pub, err := base64.StdEncoding.DecodeString(k)
		if err == nil && len(pub) == ed25519.PublicKeySize && ed25519.Verify(pub, signedText(app, manifest), raw) {
			good = true
		}
	}
	if !good {
		return nil, ErrSignature
	}
	m := &Manifest{}
	if err := json.Unmarshal(manifest, m); err != nil {
		return nil, ErrManifest
	}
	return m, m.check(app)
}

func (m *Manifest) check(app string) error {
	if m.Format != 1 || m.App != app || !versionRE.MatchString(m.Version) || (m.Channel != "stable" && m.Channel != "test") {
		return ErrManifest
	}
	if strings.Contains(m.Version, "-") && m.Channel != "test" {
		return fmt.Errorf("%w: a test version in the stable channel", ErrManifest)
	}
	for _, p := range m.Packages {
		if !fileRE.MatchString(p.File) || strings.Contains(p.File, "..") || p.Size <= 0 || p.Size > maxPackage || !shaRE.MatchString(p.SHA256) {
			return ErrManifest
		}
	}
	return nil
}

// Newer reports whether version a is newer than b. Test versions come before
// the release with the same number. Something unreadable is never newer.
func Newer(a, b string) bool {
	x, y := versionRE.FindStringSubmatch(a), versionRE.FindStringSubmatch(b)
	if x == nil {
		return false
	}
	if y == nil {
		return true
	}
	for i := 1; i <= 4; i++ {
		m, n := number(x[i], i), number(y[i], i)
		if m != n {
			return m > n
		}
	}
	return false
}

func number(s string, i int) int {
	if s == "" && i == 4 {
		return 1 << 30 // a full release is newer than its test versions
	}
	n, _ := strconv.Atoi(s)
	return n
}
