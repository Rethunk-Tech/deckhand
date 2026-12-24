// Package web is the one capped HTTP client the registry lookups share.
package web

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	httpkit "github.com/Rethunk-Tech/go-httpkit"

	"github.com/Rethunk-Tech/deckhand/internal/sh"
)

var client = &http.Client{
	Timeout:   30 * time.Second,
	Transport: &httpkit.Transport{UserAgent: "deckhand", Base: &cache{dir: defaultCacheDir(), base: http.DefaultTransport}},
}

// JSON GETs url and decodes the JSON body into out.
func JSON(ctx context.Context, url, accept string, out any) error {
	return JSONAuth(ctx, url, accept, "", out)
}

// JSONAuth is JSON with an Authorization header value when auth is not empty.
func JSONAuth(ctx context.Context, url, accept, auth string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
	if err != nil {
		return fmt.Errorf("request %s: %w", url, err)
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	if err := httpkit.DoJSON(client, req, out, httpkit.JSONOptions{}); err != nil {
		return fmt.Errorf("get %s: %w", url, err)
	}
	return nil
}

// Text GETs url and returns the body.
func Text(ctx context.Context, url string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
	if err != nil {
		return "", fmt.Errorf("request %s: %w", url, err)
	}
	b, err := httpkit.DoCapped(client, req, httpkit.DefaultJSONLimit, nil)
	if err != nil {
		return "", fmt.Errorf("get %s: %w", url, err)
	}
	return string(b), nil
}

// GitHubAuth returns a Bearer header from gh, or empty: the keyring login first, since a
// GITHUB_TOKEN in the env is often narrower (no read:packages), then whatever gh serves.
// The unauthenticated API allows 60 calls an hour, which a few reports exhaust.
var githubAuthOnce sync.Once
var githubAuth string

func GitHubAuth(ctx context.Context) string {
	githubAuthOnce.Do(func() {
		for _, env := range [][]string{{"GITHUB_TOKEN=", "GH_TOKEN="}, nil} {
			out, err := sh.Run(ctx, "", env, "gh", "auth", "token")
			if err == nil && strings.TrimSpace(out) != "" {
				githubAuth = "Bearer " + strings.TrimSpace(out)
				return
			}
		}
	})
	return githubAuth
}

// TextFollowing is Text that also returns the first redirect's target, for a URL whose redirect
// names something the body does not (a GitHub latest-release download names its tag).
func TextFollowing(ctx context.Context, url string) (body, firstRedirect string, err error) {
	hc := *client
	hc.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) == 1 {
			firstRedirect = req.URL.String()
		}
		if len(via) >= 10 {
			return fmt.Errorf("stopped after %d redirects", len(via))
		}
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
	if err != nil {
		return "", "", fmt.Errorf("request %s: %w", url, err)
	}
	b, err := httpkit.DoCapped(&hc, req, httpkit.DefaultJSONLimit, nil)
	if err != nil {
		return "", "", fmt.Errorf("get %s: %w", url, err)
	}
	return string(b), firstRedirect, nil
}
