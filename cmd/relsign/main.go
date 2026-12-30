// relsign makes the files of a release.
//
//	relsign keygen KEYFILE                       a new signing key; prints the public part
//	relsign public                               the public part of the key in RELEASE_KEY
//	relsign resources DIR VERSION                icon, manifest and version of the Windows program
//	relsign pack OUT.zip FILE...                 the package, always the same bytes for the same files
//	relsign setup APP.exe PACKAGE.zip OUT.exe    the setup file
//	relsign sign -version V -channel C -notes NOTES.json -key KEYFILE DIR windows-amd64=PACKAGE.zip
//	                                             release.json and release.json.sig in DIR
//	relsign verify DIR VERSION CHANNEL PACKAGE.zip
//	                                             would the app take what sign has made?
//
// The key can also come from the RELEASE_KEY environment variable.
package main

import (
	"archive/zip"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/yagofor/upstroke/internal/brand"
	"github.com/yagofor/upstroke/internal/update"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "relsign:", err)
		os.Exit(1)
	}
}

func run(a []string) error {
	switch {
	case len(a) == 2 && a[0] == "keygen":
		return keygen(a[1])
	case len(a) == 1 && a[0] == "public":
		key, err := readKey("")
		if err != nil {
			return err
		}
		fmt.Println(base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey)))
		return nil
	case len(a) == 3 && a[0] == "resources":
		return resources(a[1], a[2])
	case len(a) >= 3 && a[0] == "pack":
		return pack(a[1], a[2:])
	case len(a) == 4 && a[0] == "setup":
		return setup(a[1], a[2], a[3])
	case len(a) > 1 && a[0] == "sign":
		return sign(a[1:])
	case len(a) == 5 && a[0] == "verify":
		return verify(a[1], a[2], a[3], a[4])
	}
	return errors.New("unknown command; see the comment at the top of cmd/relsign/main.go")
}

func keygen(file string) error {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600) // never replaces a key
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintln(f, base64.StdEncoding.EncodeToString(key.Seed())); err != nil {
		return err
	}
	fmt.Println(base64.StdEncoding.EncodeToString(pub))
	return f.Close()
}

func pack(out string, files []string) error {
	f, err := os.Create(out)
	if err != nil {
		return err
	}
	z := zip.NewWriter(f)
	sort.Strings(files)
	for _, p := range files {
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		h := &zip.FileHeader{Name: filepath.Base(p), Method: zip.Deflate, Modified: time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)}
		h.SetMode(0o755)
		w, err := z.CreateHeader(h)
		if err != nil {
			return err
		}
		if _, err := w.Write(b); err != nil {
			return err
		}
	}
	if err := z.Close(); err != nil {
		return err
	}
	return f.Close()
}

func setup(app, pkg, out string) error {
	f, err := os.OpenFile(out, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	for _, p := range []string{app, pkg} {
		r, err := os.Open(p)
		if err != nil {
			return err
		}
		_, err = io.Copy(f, r)
		r.Close()
		if err != nil {
			return err
		}
	}
	if err := f.Close(); err != nil {
		return err
	}
	z, err := zip.OpenReader(out)
	if err != nil {
		return fmt.Errorf("the setup file cannot be read back: %w", err)
	}
	z.Close()
	return nil
}

func readKey(file string) (ed25519.PrivateKey, error) {
	text := os.Getenv("RELEASE_KEY")
	if file != "" {
		b, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		text = string(b)
	}
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(text))
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, errors.New("no usable signing key")
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

func verify(dir, version, channel, file string) error {
	raw, err := os.ReadFile(filepath.Join(dir, "release.json"))
	if err != nil {
		return err
	}
	sig, err := os.ReadFile(filepath.Join(dir, "release.json.sig"))
	if err != nil {
		return err
	}
	m, err := update.Open(brand.ID, brand.UpdateKeys, raw, sig)
	if err != nil {
		return err
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(b)
	p := m.Packages["windows-amd64"]
	if m.Version != version || m.Channel != channel || p.File != filepath.Base(file) || p.Size != int64(len(b)) || p.SHA256 != hex.EncodeToString(sum[:]) {
		return errors.New("release.json is about something else")
	}
	return nil
}

func sign(a []string) error {
	fs := flag.NewFlagSet("sign", flag.ContinueOnError)
	version := fs.String("version", "", "")
	channel := fs.String("channel", "stable", "stable or test")
	notes := fs.String("notes", "", `file with {"en": ["…"], "tr": ["…"]}`)
	keyFile := fs.String("key", "", "")
	if err := fs.Parse(a); err != nil {
		return err
	}
	if fs.NArg() < 2 {
		return errors.New("name the folder and at least one platform=package")
	}
	key, err := readKey(*keyFile)
	if err != nil {
		return err
	}
	pub := base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey))
	m := update.Manifest{Format: 1, App: brand.ID, Version: *version, Channel: *channel,
		Published: time.Now().UTC().Truncate(time.Second), Notes: map[string][]string{}, Packages: map[string]update.Package{}}
	if *notes != "" {
		b, err := os.ReadFile(*notes)
		if err != nil {
			return err
		}
		if err := json.Unmarshal(b, &m.Notes); err != nil {
			return err
		}
	}
	for _, arg := range fs.Args()[1:] {
		platform, file, ok := strings.Cut(arg, "=")
		b, err := os.ReadFile(file)
		if !ok || err != nil {
			return fmt.Errorf("%s: %v", arg, err)
		}
		sum := sha256.Sum256(b)
		m.Packages[platform] = update.Package{File: filepath.Base(file), Size: int64(len(b)), SHA256: hex.EncodeToString(sum[:])}
	}
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	sig := update.Sign(key, brand.ID, raw)
	// Read it back as an installed copy would.
	if _, err := update.Open(brand.ID, []string{pub}, raw, sig); err != nil {
		return fmt.Errorf("the app would refuse this release: %w", err)
	}
	known := false
	for _, k := range brand.UpdateKeys {
		known = known || k == pub
	}
	if !known {
		fmt.Fprintln(os.Stderr, "warning: this key is not in brand.UpdateKeys, so no installed copy will accept the release")
	}
	if err := os.WriteFile(filepath.Join(fs.Arg(0), "release.json"), raw, 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(fs.Arg(0), "release.json.sig"), sig, 0o644)
}
