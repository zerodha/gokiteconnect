package kiteconnect

import (
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
)

// tokenCaptureTransport records Authorization headers and access_token query
// values without performing network I/O.
type tokenCaptureTransport struct {
	mu      sync.Mutex
	headers []string
	queries []string
}

func (t *tokenCaptureTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	t.mu.Lock()
	t.headers = append(t.headers, req.Header.Get("Authorization"))
	t.queries = append(t.queries, req.URL.Query().Get("access_token"))
	t.mu.Unlock()

	return &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader(`{"status":"success","data":{}}`)),
		Header:     make(http.Header),
		Request:    req,
	}, nil
}

func TestConcurrentAccessTokenAccess(t *testing.T) {
	client := New("test_api_key")
	transport := &tokenCaptureTransport{}
	client.SetHTTPClient(&http.Client{Transport: transport})
	client.SetAccessToken("token-initial")

	const goroutines = 32
	const iterations = 50

	var wg sync.WaitGroup
	wg.Add(goroutines * 4)

	for i := 0; i < goroutines; i++ {
		go func(id int) {
			defer wg.Done()
			for j := 0; j < iterations; j++ {
				if (id+j)%2 == 0 {
					client.SetAccessToken("token-alpha")
				} else {
					client.SetAccessToken("token-beta")
				}
			}
		}(i)

		go func() {
			defer wg.Done()
			for j := 0; j < iterations; j++ {
				_, _ = client.GetUserProfile()
			}
		}()

		go func() {
			defer wg.Done()
			for j := 0; j < iterations; j++ {
				_, _ = client.GetInstruments()
			}
		}()

		go func() {
			defer wg.Done()
			for j := 0; j < iterations; j++ {
				_, _ = client.GetOrderMargins(GetMarginParams{})
				_, _ = client.InvalidateAccessToken()
			}
		}()
	}

	wg.Wait()

	allowed := map[string]bool{
		"token test_api_key:token-initial": true,
		"token test_api_key:token-alpha":   true,
		"token test_api_key:token-beta":    true,
	}
	transport.mu.Lock()
	defer transport.mu.Unlock()
	if len(transport.headers) == 0 {
		t.Fatal("expected requests to record authorization headers")
	}
	for _, header := range transport.headers {
		if !allowed[header] {
			t.Errorf("authorization header contained an incomplete or mixed token: %q", header)
		}
	}
	allowedQuery := map[string]bool{
		"":              true,
		"token-initial": true,
		"token-alpha":   true,
		"token-beta":    true,
	}
	for _, query := range transport.queries {
		if !allowedQuery[query] {
			t.Errorf("access_token query contained an incomplete or mixed token: %q", query)
		}
	}
}
