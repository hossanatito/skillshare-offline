package cloudflare

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"

	"github.com/sardanioss/httpcloak"
)

// maxPlaylistBytes caps how much of a playlist is read into memory.
const maxPlaylistBytes = 10 << 20

// response is the part of an HTTP response the downloader uses.
type response struct {
	StatusCode int
	// ContentLength is the body's length in bytes, or -1 when unknown.
	ContentLength int64
	Body          io.ReadCloser
}

// fetcher makes GET requests. The real one uses httpcloak; tests use the
// standard library against a local server.
type fetcher interface {
	Get(ctx context.Context, url string) (*response, error)
	Close()
}

type cloakFetcher struct{ c *httpcloak.Client }

func (f cloakFetcher) Get(ctx context.Context, url string) (*response, error) {
	resp, err := withoutPanic(func() (*httpcloak.Response, error) { return f.c.Get(ctx, url) })
	if err != nil {
		return nil, err
	}
	body := resp.Body
	if body == nil {
		body = io.NopCloser(eofReader{})
	}
	return &response{
		StatusCode:    resp.StatusCode,
		ContentLength: contentLength(resp.GetHeader("Content-Length")),
		Body:          body,
	}, nil
}

func (f cloakFetcher) Close() { f.c.Close() }

// withoutPanic turns a panic in get into an error. httpcloak and the TLS
// library under it have panicked on a connection before (httpcloak 1.5.9
// resumed a TLS session with a fingerprint that can't), and a panic in a
// download takes the whole app with it. As an error it fails one request,
// which the downloader tries again.
func withoutPanic[T any](get func() (T, error)) (result T, err error) {
	defer func() {
		if r := recover(); r != nil {
			var zero T
			result, err = zero, fmt.Errorf("the connection failed inside the HTTP library: %v", r)
		}
	}()
	return get()
}

type stdFetcher struct{ c *http.Client }

func (f stdFetcher) Get(ctx context.Context, url string) (*response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := f.c.Do(req)
	if err != nil {
		return nil, err
	}
	return &response{
		StatusCode:    resp.StatusCode,
		ContentLength: resp.ContentLength,
		Body:          resp.Body,
	}, nil
}

func (f stdFetcher) Close() { f.c.CloseIdleConnections() }

// contentLength reads a Content-Length header. It is -1 when the header is
// missing or not a number.
func contentLength(header string) int64 {
	n, err := strconv.ParseInt(header, 10, 64)
	if err != nil || n < 0 {
		return -1
	}
	return n
}

type eofReader struct{}

func (eofReader) Read([]byte) (int, error) { return 0, io.EOF }

// readPlaylist fetches a playlist and returns its body, or an error for a
// non-200 status or an oversized body.
func (d *Downloader) readPlaylist(ctx context.Context, url, kind string) ([]byte, error) {
	resp, err := d.http.Get(ctx, url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d fetching %s playlist", resp.StatusCode, kind)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxPlaylistBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxPlaylistBytes {
		return nil, fmt.Errorf("%s playlist is larger than %d MB", kind, maxPlaylistBytes>>20)
	}
	return body, nil
}
