//go:build !windows

package main

import "errors"

// The Start menu exists only on Windows; ensureStartMenuShortcut returns
// before reaching these elsewhere. They keep the shared code free of build tags.

var errNoStartMenu = errors.New("start menu shortcuts exist only on Windows")

func createShortcut(string, string) error { return errNoStartMenu }

func readShortcutTarget(string) (string, error) { return "", errNoStartMenu }
