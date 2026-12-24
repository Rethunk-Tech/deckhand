package appimage

import (
	"bytes"
	"context"
	"crypto/sha1" //nolint:gosec // zsync names the target file by SHA-1; this matches it, it does not secure anything
	"crypto/sha256"
	"debug/elf"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/Rethunk-Tech/deckhand/internal/manager"
	"github.com/Rethunk-Tech/deckhand/internal/web"
)

// UpdInfo returns the AppImage's embedded update information (the .upd_info ELF section), or "".
func UpdInfo(file string) string {
	f, err := elf.Open(file)
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	s := f.Section(".upd_info")
	if s == nil {
		return ""
	}
	b, err := s.Data()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(bytes.TrimRight(b, "\x00")))
}

// ghBase is GitHub's web host; a var so tests can point it at a fake.
var ghBase = "https://github.com"

// fetchZsync fetches the release's .zsync file named by update information, and for a GitHub
// release its tag's version, since such a .zsync often names an unversioned file. An exact asset
// name on the latest release skips the API: GitHub's latest-download URL redirects through the tag.
func fetchZsync(ctx context.Context, info string) (body, tagVersion string, err error) {
	f := strings.Split(info, "|")
	if len(f) == 5 && f[0] == "gh-releases-zsync" && f[3] == "latest" && !strings.ContainsAny(f[4], "*?[") {
		body, via, err := web.TextFollowing(ctx, ghBase+"/"+f[1]+"/"+f[2]+"/releases/latest/download/"+f[4])
		if err != nil {
			return "", "", err
		}
		return body, tagFromDownload(via), nil
	}
	u, tag, err := zsyncURL(ctx, info)
	if err != nil {
		return "", "", err
	}
	body, err = web.Text(ctx, u)
	return body, tag, err
}

// tagFromDownload reads the version from a .../releases/download/TAG/ASSET URL.
func tagFromDownload(u string) string {
	_, rest, ok := strings.Cut(u, "/releases/download/")
	if !ok {
		return ""
	}
	tag, _, _ := strings.Cut(rest, "/")
	return manager.CLIVersion(tag)
}

// zsyncURL resolves update information to the URL of the release's .zsync file, and for a GitHub
// release its tag's version.
func zsyncURL(ctx context.Context, info string) (url, tagVersion string, err error) {
	f := strings.Split(info, "|")
	switch {
	case len(f) == 2 && f[0] == "zsync":
		return f[1], "", nil
	case len(f) == 5 && f[0] == "gh-releases-zsync":
		rel := "releases/latest"
		if f[3] != "latest" {
			rel = "releases/tags/" + f[3]
		}
		var doc struct {
			Tag    string `json:"tag_name"`
			Assets []struct {
				Name string `json:"name"`
				URL  string `json:"browser_download_url"`
			} `json:"assets"`
		}
		if err := web.JSONAuth(ctx, apiBase+"/repos/"+f[1]+"/"+f[2]+"/"+rel, "application/vnd.github+json", web.GitHubAuth(ctx), &doc); err != nil {
			return "", "", err
		}
		for _, a := range doc.Assets {
			if ok, _ := path.Match(f[4], a.Name); ok {
				return a.URL, manager.CLIVersion(doc.Tag), nil
			}
		}
		return "", "", fmt.Errorf("no release asset matches %s", f[4])
	}
	return "", "", fmt.Errorf("unsupported update information %q", info)
}

var (
	shaRE     = regexp.MustCompile(`(?m)^SHA-1:\s*([0-9a-f]{40})\s*$`)
	nameRE    = regexp.MustCompile(`(?m)^Filename:\s*(\S+)\s*$`)
	fileVerRE = regexp.MustCompile(`\d+(?:\.\d+)+`)
)

// ZsyncHeader reads the target file's SHA-1 and the version in its file name from a .zsync file.
func ZsyncHeader(body string) (sha, version string) {
	head, _, _ := strings.Cut(body, "\n\n")
	if m := shaRE.FindStringSubmatch(head); m != nil {
		sha = m[1]
	}
	if m := nameRE.FindStringSubmatch(head); m != nil {
		version = fileVerRE.FindString(m[1])
	}
	return sha, version
}

// checkEmbedded does what GearLever's --list-updates does for embedded zsync information: an
// update is pending when the release's SHA-1 differs from the local file's.
func (m *Manager) checkEmbedded(ctx context.Context, p *manager.Pkg, info string) error {
	body, tagVersion, err := fetchZsync(ctx, info)
	if err != nil {
		return err
	}
	want, version := ZsyncHeader(body)
	if version == "" {
		version = tagVersion
	}
	if want == "" {
		return errors.New("zsync file has no SHA-1")
	}
	have, err := m.fileSHA1(p.Meta["path"])
	if err != nil {
		return err
	}
	p.Meta["zsync_version"] = version
	if have != want {
		p.Meta["pending"], p.Meta["next"] = "1", version
	}
	return nil
}

// fileSHA1 hashes an AppImage, remembering the answer by path, size and mtime under the deckhand
// cache: the files are hundreds of MB and rarely change.
func (m *Manager) fileSHA1(file string) (string, error) {
	fi, err := os.Stat(file)
	if err != nil {
		return "", err
	}
	stamp := strconv.FormatInt(fi.Size(), 10) + " " + strconv.FormatInt(fi.ModTime().UnixNano(), 10)
	k := sha256.Sum256([]byte(file))
	memo := ""
	if m.cache != "" {
		memo = filepath.Join(m.cache, hex.EncodeToString(k[:16]))
		if b, err := os.ReadFile(memo); err == nil { //nolint:gosec // a hash-named file under our cache dir
			if st, sum, ok := strings.Cut(string(b), "\t"); ok && st == stamp {
				return sum, nil
			}
		}
	}
	f, err := os.Open(file) //nolint:gosec // an AppImage GearLever lists
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha1.New() //nolint:gosec // see the import
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	sum := hex.EncodeToString(h.Sum(nil))
	if memo != "" && os.MkdirAll(m.cache, 0o700) == nil {
		_ = os.WriteFile(memo, []byte(stamp+"\t"+sum), 0o600)
	}
	return sum, nil
}
