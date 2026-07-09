// Package selfupdate is the §C update-distribution injection point (releases.go:11-20,
// DEFER-P5 D-1). The server side provides a ROOT-signed release POINTER; THIS package
// is the consumer side — the download → verify → atomic-swap mechanism that was
// deliberately deferred there.
//
// Updater is the NAMED seam. The shipped implementation (GitHubUpdater) resolves
// releases from the public GitHub releases channel that goreleaser publishes to
// github.com/fire17/Tokenomics (.goreleaser.yaml). The enterprise signed-pointer
// channel — GET /v1/releases/{v} verified against the pinned ROOT key
// (internal/sign.VerifyRelease, already wired in `agent verify-release`) — is a
// SECOND Updater implementation that plugs in here later without touching callers.
package selfupdate

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// Release is a resolved, installable release: a version and the URLs needed to
// download and integrity-check the platform archive for the running GOOS/GOARCH.
type Release struct {
	Version     string `json:"version"`      // semver without a leading "v"
	AssetName   string `json:"asset"`        // archive filename, e.g. tokenomics_1.0.0_darwin_arm64.tar.gz
	AssetURL    string `json:"asset_url"`    // archive download URL
	ChecksumURL string `json:"checksum_url"` // checksums.txt download URL

	// WantSHA256 optionally binds Apply to an EXPECTED archive digest (hex). When
	// set, Apply requires sha256(archive)==WantSHA256 IN ADDITION to the
	// checksums.txt match — the enterprise server-driven path threads the
	// ROOT-signed ReleasePtr.SHA256 here so a compromised GitHub asset (or a
	// forged checksums.txt) cannot swap an un-authorized binary. Empty = no
	// extra binding (the `tokenomics update` path relies on checksums.txt alone).
	WantSHA256 string `json:"want_sha256,omitempty"`
}

// Updater is the §C self-update seam: resolve whether a newer release exists, and
// apply it. Check returns (nil, nil) when the running binary is already current —
// a nil Release is "nothing to do", never an error. Apply must verify integrity
// before it touches the on-disk binary.
type Updater interface {
	Check(ctx context.Context) (*Release, error)
	Apply(ctx context.Context, rel *Release) error
}

// GitHubUpdater resolves releases from the public GitHub releases API. Zero value
// is not usable; construct with NewGitHubUpdater. The apiBase/client fields are
// unexported seams the in-package tests point at an httptest server (no live
// network in tests); production uses api.github.com.
type GitHubUpdater struct {
	current string // running version (internal/version.Version), semver, may be prefixed "v"
	owner   string
	repo    string
	goos    string
	goarch  string
	apiBase string
	client  *http.Client
}

// NewGitHubUpdater builds the production updater for the public fire17/Tokenomics
// releases channel. current is the running binary's version.
func NewGitHubUpdater(current string) *GitHubUpdater {
	return &GitHubUpdater{
		current: current,
		owner:   "fire17",
		repo:    "Tokenomics",
		goos:    runtime.GOOS,
		goarch:  runtime.GOARCH,
		apiBase: "https://api.github.com",
		client:  &http.Client{},
	}
}

// ghRelease is the subset of the GitHub releases/latest payload we consume.
type ghRelease struct {
	TagName string `json:"tag_name"`
	Assets  []struct {
		Name string `json:"name"`
		URL  string `json:"browser_download_url"`
	} `json:"assets"`
}

// Check fetches the latest published release and returns it only if its version is
// strictly newer than the running one (never a downgrade). releases/latest excludes
// prereleases and drafts by design, so an rc-only channel yields 404 → treated as
// "no stable release yet" (nil, nil), not an error.
func (g *GitHubUpdater) Check(ctx context.Context) (*Release, error) {
	url := fmt.Sprintf("%s/repos/%s/%s/releases/latest", g.apiBase, g.owner, g.repo)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	res, err := g.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return nil, nil // no stable release published yet
	}
	if res.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		return nil, fmt.Errorf("github releases/latest returned %s: %s", res.Status, strings.TrimSpace(string(body)))
	}
	var gr ghRelease
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&gr); err != nil {
		return nil, fmt.Errorf("decode release: %w", err)
	}

	latest := strings.TrimPrefix(gr.TagName, "v")
	if compareSemver(latest, strings.TrimPrefix(g.current, "v")) <= 0 {
		return nil, nil // already current (or ahead) — never downgrade
	}
	return g.buildRelease(latest, gr)
}

// ReleaseFor resolves a SPECIFIC published release by version (the enterprise
// server-driven path: DesiredState.Release names the exact version to converge
// to). It fetches GET /releases/tags/v{version} and returns the installable
// Release for the running GOOS/GOARCH — WITHOUT any newer/older comparison. The
// caller (the agent run loop) already decided this is the desired version and
// guards downgrades; ReleaseFor only resolves the artifact URLs. A 404 (the
// server pinned a version that is not published for this platform) is a real
// error, not "nothing to do".
func (g *GitHubUpdater) ReleaseFor(ctx context.Context, version string) (*Release, error) {
	v := strings.TrimPrefix(version, "v")
	url := fmt.Sprintf("%s/repos/%s/%s/releases/tags/v%s", g.apiBase, g.owner, g.repo, v)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	res, err := g.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		return nil, fmt.Errorf("github releases/tags/v%s returned %s: %s", v, res.Status, strings.TrimSpace(string(body)))
	}
	var gr ghRelease
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&gr); err != nil {
		return nil, fmt.Errorf("decode release: %w", err)
	}
	return g.buildRelease(v, gr)
}

// buildRelease pairs a resolved version with the asset + checksums URLs for the
// running platform, pulled from the release's asset list.
func (g *GitHubUpdater) buildRelease(version string, gr ghRelease) (*Release, error) {
	assetName := g.assetName(version)
	rel := &Release{Version: version, AssetName: assetName}
	for _, a := range gr.Assets {
		switch a.Name {
		case assetName:
			rel.AssetURL = a.URL
		case "checksums.txt":
			rel.ChecksumURL = a.URL
		}
	}
	if rel.AssetURL == "" {
		return nil, fmt.Errorf("release %s has no asset %q for %s/%s", version, assetName, g.goos, g.goarch)
	}
	if rel.ChecksumURL == "" {
		return nil, fmt.Errorf("release %s has no checksums.txt", version)
	}
	return rel, nil
}

// assetName reproduces the goreleaser archive name_template
// (tokenomics_{version}_{os}_{arch}) with the per-OS format override (.goreleaser.yaml):
// tar.gz everywhere except windows (zip).
func (g *GitHubUpdater) assetName(version string) string {
	ext := "tar.gz"
	if g.goos == "windows" {
		ext = "zip"
	}
	return fmt.Sprintf("tokenomics_%s_%s_%s.%s", version, g.goos, g.goarch, ext)
}

// Apply downloads the release archive and its checksums, VERIFIES the archive's
// sha256 against checksums.txt BEFORE touching disk, extracts the tokenomics
// binary, and atomically swaps it over the running executable. A checksum mismatch
// aborts with no on-disk change. The temp file is written in the executable's own
// directory so the final rename is atomic (same filesystem); it is cleaned up on
// any failure.
func (g *GitHubUpdater) Apply(ctx context.Context, rel *Release) error {
	if rel == nil {
		return fmt.Errorf("selfupdate: nil release")
	}
	archive, err := download(ctx, g.client, rel.AssetURL)
	if err != nil {
		return fmt.Errorf("download archive: %w", err)
	}
	sums, err := download(ctx, g.client, rel.ChecksumURL)
	if err != nil {
		return fmt.Errorf("download checksums: %w", err)
	}

	want, ok := checksumFor(sums, rel.AssetName)
	if !ok {
		return fmt.Errorf("checksums.txt has no entry for %s", rel.AssetName)
	}
	got := sha256.Sum256(archive)
	gotHex := hex.EncodeToString(got[:])
	if gotHex != want {
		return fmt.Errorf("checksum mismatch for %s: refusing to install", rel.AssetName)
	}
	// Enterprise binding: when the caller threaded a ROOT-signed expected digest,
	// the archive MUST match it too — a forged checksums.txt alone cannot pass.
	if rel.WantSHA256 != "" && gotHex != rel.WantSHA256 {
		return fmt.Errorf("archive sha256 does not match the authorized release digest: refusing to install")
	}

	bin, err := extractBinary(rel.AssetName, archive, g.goos)
	if err != nil {
		return fmt.Errorf("extract binary: %w", err)
	}
	return swapExecutable(bin)
}

// download reads a URL fully into memory (release archives are a few MB — small
// enough, and the sha256 needs every byte anyway).
func download(ctx context.Context, client *http.Client, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s returned %s", url, res.Status)
	}
	return io.ReadAll(io.LimitReader(res.Body, 256<<20))
}

// checksumFor parses a `<sha256hex>  <filename>` checksums.txt and returns the hex
// digest recorded for name.
func checksumFor(sums []byte, name string) (string, bool) {
	for _, line := range strings.Split(string(sums), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[1] == name {
			return fields[0], true
		}
	}
	return "", false
}

// extractBinary pulls the `tokenomics` (or tokenomics.exe on windows) binary out of
// the release archive — tar.gz normally, zip on windows — matching by basename so
// it is robust to any archive nesting.
func extractBinary(assetName string, archive []byte, goos string) ([]byte, error) {
	binName := "tokenomics"
	if goos == "windows" {
		binName = "tokenomics.exe"
	}
	if strings.HasSuffix(assetName, ".zip") {
		return extractZip(archive, binName)
	}
	return extractTarGz(archive, binName)
}

func extractTarGz(archive []byte, binName string) ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag == tar.TypeReg && filepath.Base(h.Name) == binName {
			return io.ReadAll(io.LimitReader(tr, 256<<20))
		}
	}
	return nil, fmt.Errorf("binary %q not found in archive", binName)
}

func extractZip(archive []byte, binName string) ([]byte, error) {
	zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return nil, err
	}
	for _, f := range zr.File {
		if filepath.Base(f.Name) == binName {
			rc, err := f.Open()
			if err != nil {
				return nil, err
			}
			defer rc.Close()
			return io.ReadAll(io.LimitReader(rc, 256<<20))
		}
	}
	return nil, fmt.Errorf("binary %q not found in archive", binName)
}

// executablePath resolves the running binary's path; a package var so the swap
// tests can target a temp file instead of the test binary itself.
var executablePath = os.Executable

// swapExecutable atomically replaces the running executable with bin. It writes a
// temp file in the executable's directory (same filesystem → rename is atomic),
// carries over the old binary's file mode (falling back to owner-only 0700), then
// renames over the target. The temp file is removed on any failure so a partial
// download never lingers.
func swapExecutable(bin []byte) error {
	exe, err := executablePath()
	if err != nil {
		return err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved // replace the real file, not a symlink into it
	}
	dir := filepath.Dir(exe)
	mode := os.FileMode(0o700)
	if st, err := os.Stat(exe); err == nil {
		mode = st.Mode().Perm() // preserve however the user installed it
	}

	tmp, err := os.CreateTemp(dir, ".tokenomics-update-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpPath) }

	if _, err := tmp.Write(bin); err != nil {
		tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Chmod(tmpPath, mode); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(tmpPath, exe); err != nil {
		cleanup()
		return fmt.Errorf("atomic swap failed (binary unchanged): %w", err)
	}
	return nil
}

// CompareSemver is the exported entry point to compareSemver for callers outside
// this package (the agent run loop's release-drift guard): -1 if a<b, 0 if
// equal, +1 if a>b, using the same never-panic dotted-core + prerelease rules.
func CompareSemver(a, b string) int { return compareSemver(a, b) }

// compareSemver compares two dotted versions with optional -prerelease suffixes.
// Returns -1 if a<b, 0 if equal, +1 if a>b. Numeric core is compared field by
// field; a version WITHOUT a prerelease outranks the same core WITH one
// (1.0.0 > 1.0.0-rc1), and prerelease tags compare lexically (rc2 > rc1). Missing
// or non-numeric core fields count as 0 so malformed input never panics.
func compareSemver(a, b string) int {
	acore, apre := splitPre(a)
	bcore, bpre := splitPre(b)
	an, bn := splitNums(acore), splitNums(bcore)
	for i := 0; i < 3; i++ {
		if an[i] != bn[i] {
			if an[i] < bn[i] {
				return -1
			}
			return 1
		}
	}
	switch {
	case apre == "" && bpre == "":
		return 0
	case apre == "": // a is a full release, b is a prerelease of the same core
		return 1
	case bpre == "":
		return -1
	case apre < bpre:
		return -1
	case apre > bpre:
		return 1
	}
	return 0
}

func splitPre(v string) (core, pre string) {
	if i := strings.IndexByte(v, '-'); i >= 0 {
		return v[:i], v[i+1:]
	}
	return v, ""
}

func splitNums(core string) [3]int {
	var out [3]int
	for i, p := range strings.SplitN(core, ".", 3) {
		if i > 2 {
			break
		}
		out[i], _ = strconv.Atoi(strings.TrimSpace(p))
	}
	return out
}
