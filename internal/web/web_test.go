package web

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

type answers func(*http.Request) *http.Response

func (f answers) RoundTrip(r *http.Request) (*http.Response, error) { return f(r), nil }

func answer(status int, body string, header ...string) *http.Response {
	resp := &http.Response{StatusCode: status, Status: http.StatusText(status), Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}
	for i := 0; i < len(header); i += 2 {
		resp.Header.Set(header[i], header[i+1])
	}
	return resp
}

// clientOf returns a Client with 10 seconds between requests, for a web that answers so.
func clientOf(f answers) *Client {
	client := NewClient(10 * time.Second)
	client.http.Transport = f
	return client
}

func TestRequestsToOneHostAreSpaced(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client := clientOf(func(r *http.Request) *http.Response { return answer(200, r.Header.Get("User-Agent")) })
		start := time.Now()
		for _, step := range []struct {
			url   string
			after time.Duration
		}{{"https://a.example/1", 0}, {"https://b.example/", 0}, {"https://a.example/2", 10 * time.Second}, {"https://a.example/3", 20 * time.Second}} {
			body, err := client.Get(t.Context(), step.url)
			if err != nil || string(body) != UserAgent {
				t.Errorf("%s: %q, %v", step.url, body, err)
			}
			if after := time.Since(start); after != step.after {
				t.Errorf("%s was asked after %s, want %s", step.url, after, step.after)
			}
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if _, err := client.Get(ctx, "https://a.example/4"); err != context.DeadlineExceeded {
			t.Errorf("waiting did not stop: %v", err)
		}
	})
}

func TestAHostCanAskForAPause(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for name, test := range map[string]struct {
			refusal *http.Response
			pause   time.Duration
		}{
			"seconds":        {answer(503, "", "Retry-After", "3600"), time.Hour},
			"date":           {answer(403, "", "Retry-After", time.Now().Add(2*time.Hour).UTC().Format(http.TimeFormat)), 2 * time.Hour},
			"429 alone":      {answer(429, ""), 10 * time.Minute},
			"503 alone":      {answer(503, ""), 0},
			"a date gone by": {answer(503, "", "Retry-After", "Fri, 31 Dec 1999 23:59:59 GMT"), 0},
		} {
			requests := 0
			client := clientOf(func(*http.Request) *http.Response {
				if requests++; requests == 1 {
					return test.refusal
				}
				return answer(200, "ok")
			})
			if _, err := client.Get(t.Context(), "https://a.example/"); err == nil {
				t.Errorf("%s: no error", name)
			}
			if test.pause > 0 {
				if _, err := client.Get(t.Context(), "https://a.example/"); err == nil || requests != 1 {
					t.Errorf("%s: asked again during the pause: %v", name, err)
				}
				time.Sleep(test.pause)
			}
			if body, err := client.Get(t.Context(), "https://a.example/"); err != nil || string(body) != "ok" {
				t.Errorf("%s: %q, %v after the pause", name, body, err)
			}
		}
	})
}

func TestAnUnchangedPageIsNotSentAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var since string
		var reply *http.Response
		client := clientOf(func(r *http.Request) *http.Response {
			since = r.Header.Get("If-Modified-Since")
			return reply
		})
		for _, step := range []struct {
			since string
			reply *http.Response
			want  string
		}{
			{"", answer(200, "one", "Last-Modified", "Monday"), "one"},
			{"Monday", answer(304, ""), "one"},
			{"Monday", answer(200, "two"), "two"}, // and its host no longer dates it
			{"", answer(200, "three"), "three"},
		} {
			reply = step.reply
			if body, err := client.Get(t.Context(), "https://a.example/"); err != nil || string(body) != step.want || since != step.since {
				t.Errorf("%q, %v, want %q; asked for changes since %q, want %q", body, err, step.want, since, step.since)
			}
		}
	})
}

func TestAPageHasALimit(t *testing.T) {
	client := clientOf(func(*http.Request) *http.Response { return answer(200, strings.Repeat("x", maxBody+1)) })
	if _, err := client.Get(t.Context(), "https://a.example/"); err == nil {
		t.Error("no error")
	}
}
