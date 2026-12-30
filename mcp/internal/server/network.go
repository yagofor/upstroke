package server

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// On Windows, only looking at a path on another computer sends the user's sign-in
// there. So such a path is found out before the disk is touched.

var errNetwork = errors.New("a path on the network")

// networkName tells whether the text of a path names another computer. This also
// covers \\?\ and \\.\, which nobody needs for a project folder.
func networkName(path string) bool {
	return strings.HasPrefix(strings.ReplaceAll(path, `\`, "/"), "//")
}

// onNetwork returns errNetwork if a path, or a link on the way to it, leads to a
// network. It asks each folder what it is before it goes into it, and never opens
// what a link points to without having looked at the name first.
func onNetwork(path string) error {
	if networkName(path) {
		return errNetwork
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return err
	}
links:
	for range 40 { // more links than that are a circle
		if networkName(path) || networkDrive(filepath.VolumeName(path)) {
			return errNetwork
		}
		at := filepath.VolumeName(path) + string(filepath.Separator)
		rest := strings.Split(strings.TrimPrefix(path, at), string(filepath.Separator))
		for i, name := range rest {
			at = filepath.Join(at, name)
			st, err := os.Lstat(at)
			if err != nil {
				return nil // there is nothing, so nothing will be opened either
			}
			if st.Mode()&(fs.ModeSymlink|fs.ModeIrregular) == 0 {
				continue
			}
			to, err := os.Readlink(at)
			if err != nil || strings.HasPrefix(to, `\\?\Volume{`) { // not a link, or a disk of this computer
				if st.Mode()&fs.ModeSymlink != 0 && err != nil {
					return errNetwork
				}
				continue
			}
			if networkName(to) {
				return errNetwork
			}
			if !filepath.IsAbs(to) {
				to = filepath.Join(filepath.Dir(at), to)
			}
			path = filepath.Join(append([]string{to}, rest[i+1:]...)...)
			continue links
		}
		return nil
	}
	return errNetwork
}

// realPath follows links like filepath.EvalSymlinks, but never to a network.
func realPath(path string) (string, error) {
	if err := onNetwork(path); err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(path)
}
