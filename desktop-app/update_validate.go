package main

import (
	"fmt"
	"regexp"
	"strings"
)

// The app's self-update accepts only STR's own release files. The update
// check (CheckAppUpdate) and the release manifest (ResolveUpdateAsset) are
// both read over TLS from STR's own hosts; these checks make sure that what
// they name stays inside STR's GitHub releases even so.

// releaseVersionRe is the only version shape a release tag has.
var releaseVersionRe = regexp.MustCompile(`^v\d+\.\d+\.\d+(-preview\.\d+)?$`)

// validReleaseVersion reports whether v is a release tag like v1.16.1.
func validReleaseVersion(v string) bool {
	return releaseVersionRe.MatchString(v)
}

// releaseDownloadPrefix is where every artifact of release version lives.
func releaseDownloadPrefix(version string) string {
	return "https://github.com/JRpersonal/streborn/releases/download/" + version + "/"
}

// validAssetFilename reports whether name is a plain file name: no directory
// part, no parent reference, nothing a path join could climb out with.
func validAssetFilename(name string) bool {
	if name == "" || name == "." || name == ".." || len(name) > 128 {
		return false
	}
	if strings.ContainsAny(name, `/\:`) || strings.Contains(name, "..") {
		return false
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

// checkReleaseAsset refuses an artifact that is not one of release version's
// own files: its URL must sit directly under the release's download folder and
// its file name must be a plain name. An empty filename is allowed (the
// staged name is then built from the version) as long as the URL holds.
func checkReleaseAsset(version, assetURL, filename string) error {
	prefix := releaseDownloadPrefix(version)
	if !strings.HasPrefix(assetURL, prefix) {
		return fmt.Errorf("release %s: asset URL is not one of the release's own files", version)
	}
	base := strings.TrimPrefix(assetURL, prefix)
	if !validAssetFilename(base) || strings.ContainsAny(base, "?#%") {
		return fmt.Errorf("release %s: asset URL is not one of the release's own files", version)
	}
	if filename != "" && !validAssetFilename(filename) {
		return fmt.Errorf("release %s: asset file name %q is not a plain file name", version, filename)
	}
	return nil
}
