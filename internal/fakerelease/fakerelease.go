// Package fakerelease is the fake release server of the system scenarios:
// it serves a folder of releases as GitHub serves them, over TLS on the
// loopback. Only an aeat built with the aeattesthook tag reads its address
// (update.HookFile), and it checks every SHA-256 as a release build does:
// the server changes where aeat downloads from, not what it checks.
package fakerelease

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/uesteibar/aeat-cli/internal/update"
)

const (
	// NotesFile in the folder of a release holds its notes, the body of
	// the release on GitHub.
	NotesFile = "notes.md"

	listPath     = "/repos/" + update.Repository + "/releases"
	downloadPath = "/download/"
	modeHook     = 0o644
	prerelease   = "-" // a tag with a hyphen is a pre-release, as the workflow makes it
)

// Server serves the release folder dir: dir/<tag>/<asset>.
type Server struct {
	URL   string // the root of the server
	API   string // the release list, as update.Hook.API
	CAPEM string // the CA of its certificate, as update.Hook.CAPEM
	dir   string
	srv   *httptest.Server
}

// Start serves dir on a free loopback port.
func Start(dir string) (*Server, error) {
	s := &Server{dir: dir}
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+listPath, s.list)
	mux.HandleFunc("GET "+downloadPath+"{tag}/{name}", s.download)
	s.srv = httptest.NewUnstartedServer(mux)
	s.srv.StartTLS()
	cert := s.srv.Certificate()
	if cert == nil {
		s.srv.Close()
		return nil, errors.New("fakerelease: no certificate")
	}
	s.URL = s.srv.URL
	s.API = s.URL + listPath
	s.CAPEM = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw}))
	return s, nil
}

// Close stops the server.
func (s *Server) Close() { s.srv.Close() }

// Serve runs a server on dir until ctx ends, after it wrote the hook file
// that names it. ready, when set, gets the server once it listens.
func Serve(ctx context.Context, dir, hookFile string, ready func(*Server)) error {
	s, err := Start(dir)
	if err != nil {
		return err
	}
	defer s.Close()
	data, err := json.Marshal(update.Hook{API: s.API, CAPEM: s.CAPEM})
	if err != nil {
		return err
	}
	if err := os.WriteFile(hookFile, data, modeHook); err != nil {
		return err
	}
	if ready != nil {
		ready(s)
	}
	<-ctx.Done()
	return nil
}

// ReadHook reads a hook file that Serve wrote.
func ReadHook(file string) (update.Hook, error) {
	var h update.Hook
	data, err := os.ReadFile(file)
	if err == nil {
		err = json.Unmarshal(data, &h)
	}
	return h, err
}

type asset struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
	URL  string `json:"browser_download_url"`
}

type release struct {
	Tag        string  `json:"tag_name"`
	Draft      bool    `json:"draft"`
	Prerelease bool    `json:"prerelease"`
	Body       string  `json:"body"`
	Assets     []asset `json:"assets"`
}

func (s *Server) list(w http.ResponseWriter, _ *http.Request) {
	tags, err := os.ReadDir(s.dir)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	releases := []release{}
	for _, t := range tags {
		if !t.IsDir() {
			continue
		}
		r := release{Tag: t.Name(), Prerelease: strings.Contains(t.Name(), prerelease), Assets: []asset{}}
		files, err := os.ReadDir(filepath.Join(s.dir, t.Name()))
		if err != nil {
			continue
		}
		for _, f := range files {
			p := filepath.Join(s.dir, t.Name(), f.Name())
			if f.Name() == NotesFile {
				body, _ := os.ReadFile(p)
				r.Body = string(body)
				continue
			}
			info, err := f.Info()
			if err != nil || !info.Mode().IsRegular() {
				continue
			}
			r.Assets = append(r.Assets, asset{Name: f.Name(), Size: info.Size(), URL: s.URL + downloadPath + t.Name() + "/" + f.Name()})
		}
		releases = append(releases, r)
	}
	sort.Slice(releases, func(i, j int) bool { return releases[i].Tag > releases[j].Tag })
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(releases)
}

func (s *Server) download(w http.ResponseWriter, r *http.Request) {
	tag, name := r.PathValue("tag"), r.PathValue("name")
	for _, part := range []string{tag, name} {
		if part == "" || part != path.Base(part) || strings.HasPrefix(part, ".") || part == NotesFile {
			http.NotFound(w, r)
			return
		}
	}
	data, err := os.ReadFile(filepath.Join(s.dir, tag, name))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", fmt.Sprint(len(data)))
	_, _ = w.Write(data)
}
