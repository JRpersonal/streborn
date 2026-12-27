//go:build !linux

package webui

import "os"

func dropFileCache(*os.File) {}
