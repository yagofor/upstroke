package server

import "golang.org/x/sys/windows"

// networkDrive tells whether a drive letter stands for a folder on another computer.
func networkDrive(volume string) bool {
	root, err := windows.UTF16PtrFromString(volume + `\`)
	return err != nil || windows.GetDriveType(root) == windows.DRIVE_REMOTE
}
