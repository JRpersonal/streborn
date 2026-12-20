//go:build windows

package main

import (
	"fmt"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// currentOSVersion names this Windows install down to its update revision:
// "Windows 10.0.26100.4061". RtlGetVersion is not shimmed by the
// compatibility layer (GetVersionEx answers 6.2 to an unmanifested program),
// and the revision after the build number (UBR) is what a monthly cumulative
// update moves. A missing UBR leaves it at the build.
func currentOSVersion() string {
	v := windows.RtlGetVersion()
	if v == nil || v.MajorVersion == 0 {
		return ""
	}
	s := fmt.Sprintf("Windows %d.%d.%d", v.MajorVersion, v.MinorVersion, v.BuildNumber)
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows NT\CurrentVersion`, registry.QUERY_VALUE)
	if err != nil {
		return s
	}
	defer k.Close()
	if ubr, _, err := k.GetIntegerValue("UBR"); err == nil {
		s += fmt.Sprintf(".%d", ubr)
	}
	return s
}
