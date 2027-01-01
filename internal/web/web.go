// Package web fetches pages politely: from one host one at a time and spaced out, and
// not at all while the host has asked for a pause.
package web

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"sync"
	"time"
)

// UserAgent names rfs to every site it reads.
const UserAgent = "rfs/0.1 (+https://github.com/kitevi/rfs)"

// maxBody bounds a page, because pages are held in memory.
const maxBody = 16 << 20

// Client fetches pages.
type Client struct {
	http    http.Client
	spacing time.Duration
	mu      sync.Mutex
	hosts   map[string]*host
}

type host struct {
	sync.Mutex
	next  time.Time       // when it may be asked again
	pages map[string]page // those it dates, so that it need not send an unchanged one again
}

type page struct {
	modified string
	body     []byte
}

// NewClient returns a Client that leaves this much time between requests to one host.
func NewClient(spacing time.Duration) *Client {
	return &Client{http: http.Client{Transport: newChromeTransport(), Timeout: 30 * time.Second}, spacing: spacing, hosts: map[string]*host{}}
}

func (c *Client) host(name string) *host {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.hosts[name] == nil {
		c.hosts[name] = &host{pages: map[string]page{}}
	}
	return c.hosts[name]
}

// Get fetches a page when its host may be asked again.
func (c *Client) Get(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	h := c.host(req.URL.Host)
	h.Lock()
	defer h.Unlock()
	wait := time.Until(h.next)
	if wait > max(c.spacing, time.Minute) {
		return nil, fmt.Errorf("fetch %s: the host wants no requests until %s", url, h.next.Format(time.DateTime))
	}
	select {
	case <-time.After(wait):
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	req.Header.Set("User-Agent", UserAgent)
	last := h.pages[url]
	if last.modified != "" {
		req.Header.Set("If-Modified-Since", last.modified)
	}
	resp, err := c.http.Do(req)
	h.next = time.Now().Add(c.spacing)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotModified:
		return last.body, nil
	default:
		h.next = h.next.Add(max(pause(resp), 0))
		return nil, fmt.Errorf("fetch %s: %s", url, resp.Status)
	}
	body, err := io.ReadAll(http.MaxBytesReader(nil, resp.Body, maxBody))
	if err != nil {
		return nil, fmt.Errorf("fetch %s: %w", url, err)
	}
	if modified := resp.Header.Get("Last-Modified"); modified != "" {
		h.pages[url] = page{modified, body}
	}
	return body, nil
}

// pause is how long the host wants to be left alone. A 503 alone does not ask for that:
// YouTube's feed server sends them in streaks while its pages work.
func pause(resp *http.Response) time.Duration {
	after := resp.Header.Get("Retry-After")
	if seconds, err := strconv.Atoi(after); err == nil {
		return time.Duration(seconds) * time.Second
	}
	if date, err := http.ParseTime(after); err == nil {
		return time.Until(date)
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		return 10 * time.Minute
	}
	return 0
}
