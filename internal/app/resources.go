package app

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/hossanatito/skillshare-offline/internal/cloudflare"
	"github.com/hossanatito/skillshare-offline/internal/fsutil"
	"github.com/hossanatito/skillshare-offline/internal/redact"
	"github.com/hossanatito/skillshare-offline/internal/skillshare"
	"github.com/hossanatito/skillshare-offline/internal/throttle"
)

// resourceIdleTimeout aborts a resource download when no data arrives for
// this long. There is no limit on total time, so large files still work.
var resourceIdleTimeout = 60 * time.Second

// resourceHTTPClient downloads class resources. It times out stuck
// connections and slow responses; stalled bodies are handled by
// resourceIdleTimeout.
var resourceHTTPClient = newResourceHTTPClient(&http.Transport{
	Proxy:                 http.ProxyFromEnvironment,
	DialContext:           (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
	TLSHandshakeTimeout:   15 * time.Second,
	ResponseHeaderTimeout: 60 * time.Second,
	IdleConnTimeout:       90 * time.Second,
	ForceAttemptHTTP2:     true,
})

// newResourceHTTPClient returns a client that never forwards the Skillshare
// session cookies when a download redirects to another host.
func newResourceHTTPClient(transport http.RoundTripper) *http.Client {
	return &http.Client{Transport: transport, CheckRedirect: skillshare.CheckRedirect}
}

// downloadResources saves the project instructions and attachments and
// returns how many of them failed.
func downloadResources(ctx context.Context, client *skillshare.Client, webURL, resourceDir, cookies string, limiter *throttle.Limiter, rep Reporter) int {
	guide, err := client.FetchProjectGuide(ctx, webURL)
	if err != nil {
		if ctx.Err() != nil {
			return 0
		}
		err = redact.Error(err)
		rep.Log(LevelWarn, fmt.Sprintf("Fetching project guide failed: %v", err))
		return 1
	}

	attachments := guide.ProjectGuide.Attachments
	instructions := guide.ProjectGuide.ProjectGuideHTML

	if len(attachments) == 0 && instructions == "" {
		rep.Log(LevelDebug, "No resources available")
		return 0
	}

	failures := 0

	if instructions != "" {
		const name = "Project_Instructions.html"
		instPath := filepath.Join(resourceDir, name)
		htmlContent := fmt.Sprintf(`<!DOCTYPE html>
<html>
<head><meta charset="UTF-8"><title>Project Instructions</title>
<style>body { font-family: sans-serif; max-width: 800px; margin: 2em auto; padding: 0 1em; line-height: 1.6; } img { max-width: 100%%; }</style>
</head><body><h1>Project Instructions</h1>%s</body></html>`, instructions)

		rep.Resource(ResourceUpdate{Name: name, State: ResourceDownloading})
		if err := fsutil.CopyToFileAtomic(instPath, strings.NewReader(htmlContent)); err != nil {
			rep.Log(LevelError, fmt.Sprintf("Failed to save Project_Instructions.html: %v", err))
			rep.Resource(ResourceUpdate{Name: name, State: ResourceFailed, Err: err})
			failures++
		} else {
			rep.Resource(ResourceUpdate{Name: name, State: ResourceDone})
			rep.Log(LevelDebug, "Saved Project_Instructions.html")
		}
	}

	for _, att := range attachments {
		if ctx.Err() != nil {
			return failures
		}

		if att.URL == "" {
			continue
		}
		filename := resourceFilename(att.Title, att.URL)

		outputPath := filepath.Join(resourceDir, filename)
		if _, err := os.Stat(outputPath); err == nil {
			continue
		}

		rep.Log(LevelInfo, fmt.Sprintf("Downloading Resource: %s (%s)", filename, att.Size))
		rep.Resource(ResourceUpdate{Name: filename, Size: att.Size, State: ResourceDownloading})

		if err := downloadFile(ctx, att.URL, outputPath, cookies, limiter); err != nil {
			if ctx.Err() != nil {
				return failures
			}
			err = redact.Error(err)
			rep.Log(LevelError, fmt.Sprintf("Failed resource %s: %v", filename, err))
			rep.Resource(ResourceUpdate{Name: filename, Size: att.Size, State: ResourceFailed, Err: err})
			failures++
		} else {
			rep.Resource(ResourceUpdate{Name: filename, Size: att.Size, State: ResourceDone})
		}
	}
	return failures
}

// downloadFile saves urlStr to outputPath. The file only appears at
// outputPath once it is complete; a failed or interrupted download leaves
// nothing behind, so the next run retries it.
func downloadFile(ctx context.Context, urlStr, outputPath, cookies string, limiter *throttle.Limiter) error {
	reqCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, "GET", urlStr, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36")
	// Attachments are often stored on other hosts (e.g. cloud storage).
	// Only send the session cookies to Skillshare itself.
	skillshare.SetCookieIfSafe(req, cookies)

	resp, err := resourceHTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	body := fsutil.NewIdleTimeoutReader(resp.Body, resourceIdleTimeout, cancel)
	defer body.Stop()

	if err := fsutil.CopyToFileAtomic(outputPath, limiter.Reader(ctx, body)); err != nil {
		if ctx.Err() == nil && reqCtx.Err() != nil {
			return fmt.Errorf("download stalled: no data for %s", resourceIdleTimeout)
		}
		return err
	}
	return nil
}

// resourceFilename builds a safe file name for an attachment. If the title
// has no extension, the extension is taken from the URL's path (never from
// its query string) and kept only if it is short and plain.
func resourceFilename(title, rawURL string) string {
	name := cloudflare.SafeFilename(title)
	if filepath.Ext(name) != "" {
		return name
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return name
	}
	ext := strings.ToLower(path.Ext(u.Path))
	if len(ext) < 2 || len(ext) > 10 {
		return name
	}
	for _, r := range ext[1:] {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9') {
			return name
		}
	}
	return name + ext
}
