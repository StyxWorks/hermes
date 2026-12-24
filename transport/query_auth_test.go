package transport

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

// hiddenAuthQueries name an authentication key in a query that url.Values drops
// in part or in full, although the query is sent as written.
var hiddenAuthQueries = []string{
	"token=x;a=1",
	"token=abc;",
	"token=%zz",
	"Token=%zz",
	"a=1;token=x",
	"a=1;auth",
	"apikey;",
	"ok=1&api_key=%",
	"%74oken=x;",
	"+token+=%zz",
}

// harmlessQueries name no authentication key and must still be sent unchanged.
var harmlessQueries = []string{
	"a=1;b=2",
	"q=token",
	"mytoken=1",
	"token_type=1;x=auth",
	"x=%zz",
	"%zz=1",
	"q=a%3Btoken%3D1",
	"q=a%26auth%3D1",
	";&;",
}

const queryAuthRejection = "query authentication is not allowed"

// redirectOnce redirects /start to the same origin with rawQuery, and answers
// every other path with 200.
func redirectOnce(rawQuery string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/start" {
			w.Header().Set("Location", "/next?"+rawQuery)
			w.WriteHeader(http.StatusTemporaryRedirect)
		}
	}
}

func TestWrapperSendRejectsHiddenQueryAuth(t *testing.T) {
	for _, query := range hiddenAuthQueries {
		t.Run(query, func(t *testing.T) {
			server := newHitServer(t, nil)

			_, err := newTestWrapper().Send(context.Background(), Request{URL: server.URL + "/hook?" + query})
			if err == nil || !strings.Contains(err.Error(), queryAuthRejection) {
				t.Errorf("Send error = %v, want query auth rejection", err)
			}
			if hits := server.requests(); len(hits) != 0 {
				t.Errorf("server received %q", hits[0].path)
			}
		})
	}
}

func TestWrapperSendRejectsHiddenQueryAuthInRedirect(t *testing.T) {
	for _, query := range hiddenAuthQueries {
		t.Run(query, func(t *testing.T) {
			server := newHitServer(t, redirectOnce(query))

			_, err := newTestWrapper().Send(context.Background(), Request{URL: server.URL + "/start"})
			if err == nil || !strings.Contains(err.Error(), "redirect was not followed") {
				t.Errorf("Send error = %v, want refused redirect", err)
			}
			if got := len(server.requests()); got != 1 {
				t.Errorf("server received %d requests, want 1", got)
			}
		})
	}
}

func TestHTTPClientRejectsHiddenQueryAuth(t *testing.T) {
	for _, query := range hiddenAuthQueries {
		t.Run(query, func(t *testing.T) {
			server := newHitServer(t, redirectOnce(query))
			client := mustClient(t, newTestWrapper(), server.URL, HTTPClientLimits{})

			_, _, err := do(client, mustRequest(t, http.MethodGet, server.URL+"/hook?"+query, nil))
			if err == nil || !strings.Contains(err.Error(), queryAuthRejection) {
				t.Errorf("request error = %v, want query auth rejection", err)
			}
			if got := len(server.requests()); got != 0 {
				t.Errorf("server received %d requests, want 0", got)
			}

			_, _, err = do(client, mustRequest(t, http.MethodGet, server.URL+"/start", nil))
			if err == nil || !strings.Contains(err.Error(), queryAuthRejection) {
				t.Errorf("redirect error = %v, want query auth rejection", err)
			}
			for _, hit := range server.requests() {
				if hit.path != "/start" {
					t.Errorf("server received %q", hit.path)
				}
			}
		})
	}
}

func TestQueryWithoutAuthKeyIsSent(t *testing.T) {
	for _, query := range harmlessQueries {
		t.Run(query, func(t *testing.T) {
			server := newHitServer(t, redirectOnce(query))
			wrapper := newTestWrapper()
			client := mustClient(t, wrapper, server.URL, HTTPClientLimits{})

			if _, err := wrapper.Send(context.Background(), Request{URL: server.URL + "/start"}); err != nil {
				t.Fatalf("Send: %v", err)
			}
			if _, _, err := do(client, mustRequest(t, http.MethodGet, server.URL+"/next?"+query, nil)); err != nil {
				t.Fatalf("request: %v", err)
			}
			hits := server.requests()
			if len(hits) != 3 {
				t.Fatalf("server received %d requests, want 3", len(hits))
			}
			for _, hit := range hits[1:] {
				if want := "/next?" + query; hit.path != want {
					t.Errorf("server received %q, want %q", hit.path, want)
				}
			}
		})
	}
}
