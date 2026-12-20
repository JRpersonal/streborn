package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/JRpersonal/streborn/updatesig"
)

// strctl carries no speaker software of its own. It installs exactly the agent
// and Spotify engine of the release it belongs to, downloaded from that release
// and checked twice: against update.json, whose Ed25519 signature the speakers'
// own self-update trusts (updatesig), and against the release's SHA256SUMS.
// Anything that does not verify is refused; nothing is ever installed from a
// file whose hash is not the one the release signed.
//
// "Its own release" and not "the latest": the agent and the app logic that
// drives it come from one commit (CLAUDE.md, build version stamping), so an
// strctl of v1.21.0 pushes the v1.21.0 agent even when v1.21.1 is out. An older
// strctl therefore never downgrades a speaker either: the update path refuses
// to push an agent older than the one the speaker runs.

// releaseDownloadBase is the release file URL prefix; a var for tests.
var releaseDownloadBase = "https://github.com/JRpersonal/streborn/releases/download/"

// releaseFiles are the agent and engine of one release, verified.
type releaseFiles struct {
	Version   string
	Build     string
	Agent     []byte
	Engine    []byte
	AgentSHA  string
	EngineSHA string
}

// releaseVersionRe accepts only real release tags: a dev build (git describe
// with a commit suffix, or the unstamped 1.0.0) has no release to fetch from.
func isReleaseVersion(v string) bool {
	if !strings.HasPrefix(v, "v") || v == "v1.0.0" {
		return false
	}
	// v1.21.0 or v1.21.0-preview.1, never v1.20.5-17-gabcdef0(-dirty)
	if strings.Contains(v, "-g") || strings.HasSuffix(v, "-dirty") {
		return false
	}
	return true
}

// fetchSignedIndex downloads update.json and its signature for version and
// verifies both. The index names the agent's hash, which is all a plan needs.
func fetchSignedIndex(ctx context.Context, client *http.Client, version string) (updatesig.Index, error) {
	idxRaw, err := httpGetAll(ctx, client, releaseDownloadBase+version+"/"+updatesig.IndexName, 1<<20)
	if err != nil {
		return updatesig.Index{}, fmt.Errorf("release index: %w", err)
	}
	sig, err := httpGetAll(ctx, client, releaseDownloadBase+version+"/"+updatesig.SigName, 4096)
	if err != nil {
		return updatesig.Index{}, fmt.Errorf("release index signature: %w", err)
	}
	idx, err := updatesig.Verify(idxRaw, string(sig), updatesig.PublicKeys)
	if err != nil {
		return updatesig.Index{}, err
	}
	if idx.Version != version {
		return updatesig.Index{}, fmt.Errorf("the signed index is for %s, not %s", idx.Version, version)
	}
	return idx, nil
}

// fetchReleaseFiles downloads and verifies the agent and engine of version.
func fetchReleaseFiles(ctx context.Context, client *http.Client, version string) (releaseFiles, error) {
	idx, err := fetchSignedIndex(ctx, client, version)
	if err != nil {
		return releaseFiles{}, err
	}
	sumsRaw, err := httpGetAll(ctx, client, releaseDownloadBase+version+"/SHA256SUMS", 1<<20)
	if err != nil {
		return releaseFiles{}, fmt.Errorf("SHA256SUMS: %w", err)
	}
	sums := parseSHA256SUMS(string(sumsRaw))
	out := releaseFiles{Version: idx.Version, Build: idx.Build}
	get := func(name string) ([]byte, string, error) {
		want, ok := idx.Files[name]
		if !ok {
			return nil, "", fmt.Errorf("the signed index does not list %s", name)
		}
		if s := sums[name]; s != "" && s != want.SHA256 {
			return nil, "", fmt.Errorf("%s: SHA256SUMS and the signed index disagree", name)
		}
		b, err := httpGetAll(ctx, client, releaseDownloadBase+version+"/"+name, want.Size+1)
		if err != nil {
			return nil, "", fmt.Errorf("%s: %w", name, err)
		}
		if int64(len(b)) != want.Size {
			return nil, "", fmt.Errorf("%s: %d bytes, the signed index says %d", name, len(b), want.Size)
		}
		sum := sha256.Sum256(b)
		got := hex.EncodeToString(sum[:])
		if got != want.SHA256 {
			return nil, "", fmt.Errorf("%s: hash %s does not match the signed index", name, got)
		}
		return b, got, nil
	}
	if out.Agent, out.AgentSHA, err = get(updatesig.AgentFile); err != nil {
		return releaseFiles{}, err
	}
	if out.Engine, out.EngineSHA, err = get(updatesig.EngineFile); err != nil {
		return releaseFiles{}, err
	}
	return out, nil
}

// parseSHA256SUMS reads "<hash>  <name>" lines (also the "*name" binary form).
func parseSHA256SUMS(s string) map[string]string {
	out := map[string]string{}
	sc := bufio.NewScanner(strings.NewReader(s))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) != 2 || len(f[0]) != 64 {
			continue
		}
		out[strings.TrimPrefix(f[1], "*")] = strings.ToLower(f[0])
	}
	return out
}

// httpGetAll fetches url, refusing more than limit bytes.
func httpGetAll(ctx context.Context, client *http.Client, url string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "strctl/"+appVersion)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d for %s", resp.StatusCode, url)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, errors.New("answer larger than expected")
	}
	return b, nil
}

// localReleaseFiles reads agent and engine from disk, for a developer build
// that has no release (--agent-file / --engine-file). Nothing is verified
// against a signature: the person passing the files is vouching for them.
func localReleaseFiles(agentPath, enginePath string) (releaseFiles, error) {
	var out releaseFiles
	out.Version = appVersion
	b, err := os.ReadFile(agentPath)
	if err != nil {
		return out, fmt.Errorf("agent file: %w", err)
	}
	out.Agent = b
	sum := sha256.Sum256(b)
	out.AgentSHA = hex.EncodeToString(sum[:])
	if enginePath != "" {
		e, err := os.ReadFile(enginePath)
		if err != nil {
			return out, fmt.Errorf("engine file: %w", err)
		}
		out.Engine = e
		s := sha256.Sum256(e)
		out.EngineSHA = hex.EncodeToString(s[:])
	}
	return out, nil
}

// downloadClient is the client for release downloads: the files are ~30 MB.
func downloadClient() *http.Client { return &http.Client{Timeout: 10 * time.Minute} }
