package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"strings"
	"testing"
	"time"

	"github.com/enthus-appdev/atl-cli/internal/auth"
)

// errRefused is the one answer that comes without a connection.
var errRefused = errors.New("connection refused")

// answers returns a client whose attempts get the given answers in turn, and
// the number of attempts so far. An answer is a status code or an error.
func answers(t *testing.T, list ...any) (*Client, *int) {
	t.Helper()
	sent := 0
	return &Client{
		httpClient: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if sent == len(list) {
				t.Fatalf("attempt %d, want at most %d", sent+1, len(list))
			}
			answer := list[sent]
			sent++
			if answer != errRefused {
				httptrace.ContextClientTrace(req.Context()).GotConn(httptrace.GotConnInfo{})
			}
			if err, ok := answer.(error); ok {
				return nil, err
			}
			code := answer.(int)
			return &http.Response{StatusCode: code, Status: http.StatusText(code), Header: http.Header{}, Body: io.NopCloser(strings.NewReader("{}"))}, nil
		})},
		tokens: &auth.TokenSet{AccessToken: "test-token", ExpiresAt: time.Now().Add(time.Hour)},
	}, &sent
}

func TestRequestRetries(t *testing.T) {
	timeout := errors.New("timeout awaiting response headers")
	const note = "may have been carried out"

	for _, tt := range []struct {
		name    string
		method  string
		answers []any
		wantErr string // "" for success
	}{
		{"POST is sent once when no answer arrives", http.MethodPost, []any{timeout}, note},
		{"POST is sent once on a server error", http.MethodPost, []any{http.StatusBadGateway}, note},
		{"POST is repeated after a rate limit", http.MethodPost, []any{http.StatusTooManyRequests, http.StatusCreated}, ""},
		{"POST is repeated when no connection was made", http.MethodPost, []any{errRefused, http.StatusCreated}, ""},
		{"POST after a rate limit is still sent once", http.MethodPost, []any{http.StatusTooManyRequests, timeout}, note},
		{"GET is repeated when no answer arrives", http.MethodGet, []any{timeout, http.StatusOK}, ""},
		{"GET is repeated on a server error", http.MethodGet, []any{http.StatusBadGateway, http.StatusOK}, ""},
		{"PUT is repeated on a server error", http.MethodPut, []any{http.StatusBadGateway, http.StatusNoContent}, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			client, sent := answers(t, tt.answers...)
			err := client.Request(context.Background(), tt.method, "https://example.invalid", map[string]string{"a": "b"}, nil)
			if tt.wantErr == "" && err != nil {
				t.Errorf("error = %v, want none", err)
			}
			if tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Errorf("error = %v, want %q in it", err, tt.wantErr)
			}
			if *sent != len(tt.answers) {
				t.Errorf("sent %d times, want %d", *sent, len(tt.answers))
			}
		})
	}
}

func TestRequestClientErrorCarriesNoNote(t *testing.T) {
	client, _ := answers(t, http.StatusBadRequest)
	err := client.Post(context.Background(), "https://example.invalid", nil, nil)
	var apiErr *APIError
	if !errors.As(err, &apiErr) || strings.Contains(err.Error(), "carried out") {
		t.Errorf("error = %v, want the plain API error", err)
	}
}

func TestAssetsQueryIsRepeated(t *testing.T) {
	client, sent := answers(t, http.StatusBadGateway, http.StatusOK)
	if err := (&AssetsClient{client: client}).query(context.Background(), "https://example.invalid", nil, nil); err != nil || *sent != 2 {
		t.Errorf("query: error = %v after %d attempts, want success after 2", err, *sent)
	}
	client, sent = answers(t, http.StatusBadGateway)
	if err := (&AssetsClient{client: client}).do(context.Background(), http.MethodPost, "https://example.invalid", nil, nil); err == nil || *sent != 1 {
		t.Errorf("other POST: error = %v after %d attempts, want an error after 1", err, *sent)
	}
}

// A real transport: the server gets the POST once, although the redirect it
// answers with leads to a port nobody listens on.
func TestRequestOverARealConnection(t *testing.T) {
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	posts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		posts++
		http.Redirect(w, r, closed.URL, http.StatusSeeOther)
	}))
	defer server.Close()
	client := &Client{httpClient: server.Client(), tokens: &auth.TokenSet{AccessToken: "test-token", ExpiresAt: time.Now().Add(time.Hour)}}
	err := client.Post(context.Background(), server.URL, map[string]string{"a": "b"}, nil)
	if err == nil || !strings.Contains(err.Error(), "may have been carried out") || posts != 1 {
		t.Errorf("error = %v after %d posts, want the note after 1", err, posts)
	}
}
