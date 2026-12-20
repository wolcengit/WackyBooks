//go:build !linux

package server

import "os"

func systemFileIdentity(info os.FileInfo) string { return "" }
