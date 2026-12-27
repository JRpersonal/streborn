package main

import "golang.org/x/sys/windows"

// shellOpen opens a file in the program Windows has for it, asked from this
// process. Going through explorer.exe opened it as well, but behind the app:
// Windows lets only the program in front hand the front on, and explorer.exe
// was not it, so a saved sticker sheet looked as if nothing had opened.
func shellOpen(path string) error {
	verb, err := windows.UTF16PtrFromString("open")
	if err != nil {
		return err
	}
	file, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, verb, file, nil, nil, windows.SW_SHOWNORMAL)
}
