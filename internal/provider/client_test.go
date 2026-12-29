package provider

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestClientErrorsRevealNoResponseOrKey(t *testing.T) {
	var redirected bool
	elsewhere := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { redirected = true }))
	defer elsewhere.Close()
	for name, respond := range map[string]http.HandlerFunc{
		"proxy page": func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "private page for "+r.Header.Get("Authorization"), http.StatusForbidden)
		},
		"unknown code": func(w http.ResponseWriter, r *http.Request) {
			refuse(w, http.StatusConflict, "private "+r.Header.Get("Authorization"), nil)
		},
		"unreadable success": func(w http.ResponseWriter, r *http.Request) {
			w.Write([]byte("private " + r.Header.Get("Authorization")))
		},
		"malformed response": func(w http.ResponseWriter, r *http.Request) {
			connection, _, _ := http.NewResponseController(w).Hijack()
			connection.Write([]byte("private " + r.Header.Get("Authorization") + "\r\n\r\n"))
			connection.Close()
		},
		"malformed existing ID": func(w http.ResponseWriter, _ *http.Request) {
			refuse(w, http.StatusConflict, "PREREQUISITE_FAILED", map[string]any{"existingNameId": "private\nvalue"})
		},
		"redirect": func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, elsewhere.URL, http.StatusTemporaryRedirect)
		},
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(respond)
			defer server.Close()
			configured := testClient(server.URL)
			_, err := configured.generate(t.Context(), scope{"org", "project"}, generateRequest{Mode: "persist"})
			if err == nil {
				t.Fatal("the response was accepted")
			}
			if text := err.Error() + err.existingNameID; strings.Contains(text, "private") || strings.Contains(text, testKey) || strings.Contains(text, "upstream") {
				t.Fatalf("the error reveals the response: %s", text)
			}
		})
	}
	if redirected {
		t.Fatal("the client followed a redirect")
	}
}

func TestClientDistinguishesUnsentRequests(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	server.Close()
	_, err := testClient(server.URL).generate(t.Context(), scope{"org", "project"}, generateRequest{Mode: "persist"})
	if err == nil || err.outcomeUnknown {
		t.Fatalf("a refused connection reports %+v", err)
	}
}

func TestParseOrigin(t *testing.T) {
	for value, expected := range map[string]string{
		"https://Link16.example.com/":    "https://link16.example.com",
		"https://link16.example.com:443": "https://link16.example.com",
		"https://link16.example.com:80":  "https://link16.example.com:80",
		"http://localhost:3000":          "http://localhost:3000",
		"http://[::1]:80":                "http://[::1]",
		"http://link16.example.com":      "",
		"https://user:pass@example.com":  "",
		"https://link16.example.com/api": "",
		"https://link16.example.com?":    "",
		"link16.example.com":             "",
		"":                               "",
	} {
		if origin, ok := parseOrigin(value); origin != expected || ok != (expected != "") {
			t.Errorf("%q gives %q, %t", value, origin, ok)
		}
	}
}

func TestResourceIDLengthCountsUTF16(t *testing.T) {
	if !validResourceID(strings.Repeat("😀", 512)) || validResourceID(strings.Repeat("😀", 512)+"a") || validResourceID("a\u0085") {
		t.Error("the limit is 1024 UTF-16 code units without control characters")
	}
}

func testClient(origin string) *client {
	configured := newClient(origin, testKey, "test")
	configured.retryDelay = time.Millisecond
	return configured
}
