//go:build !windows

package main

// winget exists only on Windows; wingetManagedExe never reports a managed
// install elsewhere, so this is never reached in practice. It keeps the
// shared code free of build tags.

func (a *App) runWingetUpgrade(string, string) WingetUpdateResult {
	return wingetOutcome(wingetReasonUnsupported)
}

// syncWingetRecord has no record to update outside Windows.
func (a *App) syncWingetRecord(string, string) {}

// healWingetRecord has no record to mend outside Windows.
func (a *App) healWingetRecord() {}
