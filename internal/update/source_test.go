package update

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

const listJSON = `[{"tag_name":"v0.2.0","body":"Notes","assets":[{"id":3,"name":"SHA256SUMS","size":5,"browser_download_url":"%s/download/SHA256SUMS"}]}]`

func testSource(t *testing.T, h http.HandlerFunc) (*Source, *httptest.Server) {
	t.Helper()
	srv := httptest.NewTLSServer(h)
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	pool := srv.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs
	return newSource(srv.URL+"/releases", []string{u.Hostname()}, pool), srv
}

func TestSourceLists(t *testing.T) {
	var srvURL string
	s, srv := testSource(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/download/") {
			fmt.Fprint(w, "sums")
			return
		}
		fmt.Fprintf(w, listJSON, srvURL)
	})
	srvURL = srv.URL
	list, err := s.Releases(context.Background())
	if err != nil || len(list) != 1 || list[0].Tag != "v0.2.0" {
		t.Fatalf("%+v %v", list, err)
	}
	a, _ := list[0].Asset(SumsFile)
	data, err := s.Download(context.Background(), a, 100)
	if err != nil || string(data) != "sums" {
		t.Fatalf("%q %v", data, err)
	}
}

func TestSourceRefusesOtherHosts(t *testing.T) {
	other := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "[]")
	}))
	defer other.Close()
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "[]")
	}))
	defer plain.Close()
	otherHost := strings.Replace(other.URL, "127.0.0.1", "localhost", 1)

	s, srv := testSource(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases":
			http.Redirect(w, r, otherHost+"/x", http.StatusFound)
		case "/plain":
			http.Redirect(w, r, plain.URL+"/x", http.StatusFound)
		case "/same":
			http.Redirect(w, r, "/data", http.StatusFound)
		case "/data":
			fmt.Fprint(w, "ok")
		}
	})
	if _, err := s.Releases(context.Background()); !errors.Is(err, ErrHost) {
		t.Errorf("redirect to another host: %v", err)
	}
	if _, err := s.Download(context.Background(), Asset{URL: srv.URL + "/plain"}, 10); !errors.Is(err, ErrHost) {
		t.Errorf("redirect to http: %v", err)
	}
	if _, err := s.Download(context.Background(), Asset{URL: otherHost + "/x"}, 10); !errors.Is(err, ErrHost) {
		t.Errorf("an asset on another host: %v", err)
	}
	if _, err := s.Download(context.Background(), Asset{URL: strings.Replace(srv.URL, "https", "http", 1) + "/data"}, 10); !errors.Is(err, ErrHost) {
		t.Errorf("an asset over http: %v", err)
	}
	if data, err := s.Download(context.Background(), Asset{URL: srv.URL + "/same"}, 10); err != nil || string(data) != "ok" {
		t.Errorf("a redirect on an allowed host: %q %v", data, err)
	}
}

func TestSourceSizeLimit(t *testing.T) {
	s, srv := testSource(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, strings.Repeat("x", 100))
	})
	if _, err := s.Download(context.Background(), Asset{URL: srv.URL + "/big"}, 99); !errors.Is(err, ErrTooLarge) {
		t.Errorf("larger than the limit: %v", err)
	}
	if _, err := s.Download(context.Background(), Asset{URL: srv.URL + "/big", Size: 1000}, 99); !errors.Is(err, ErrTooLarge) {
		t.Errorf("the size the API names: %v", err)
	}
	if _, err := s.Download(context.Background(), Asset{URL: srv.URL + "/big"}, 100); err != nil {
		t.Errorf("at the limit: %v", err)
	}
}
