//go:build !linux

package webui

import "os"

func dropFileCache(*os.File) {}

func hasNoName(*os.File) bool { return false }
