//go:build !windows

package main

import "errors"

// shellOpen is Windows only; the other systems have their own opener.
func shellOpen(string) error { return errors.New("not on Windows") }
