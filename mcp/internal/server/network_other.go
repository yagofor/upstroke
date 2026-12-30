//go:build !windows

package server

func networkDrive(string) bool { return false }
