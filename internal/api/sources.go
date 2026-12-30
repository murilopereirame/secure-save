package api

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/murilopereirame/secure-save/internal/backup"
)

type sourceView struct {
	backup.Info
	backup.Settings
	Configurable bool `json:"configurable"`
	Find         bool `json:"find"`
}

// sources lists the services saves are pulled from. One that is slow to answer holds up only itself.
func (s *Server) sources(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	out := make([]sourceView, len(s.Backup.Sources))
	var wg sync.WaitGroup
	for i, src := range s.Backup.Sources {
		wg.Go(func() {
			v := sourceView{Info: src.Info(), Settings: backup.Settings{Ready: true}}
			if c, ok := src.(backup.Configurable); ok {
				v.Settings, v.Configurable = c.Settings(ctx), true
			}
			_, v.Find = src.(backup.Finder)
			out[i] = v
		})
	}
	wg.Wait()
	return out, nil
}

// sourceAs finds the source named in the address, if it can do T.
func sourceAs[T any](s *Server, r *http.Request) (T, error) {
	for _, src := range s.Backup.Sources {
		if t, ok := src.(T); ok && src.Info().ID == r.PathValue("id") {
			return t, nil
		}
	}
	var none T
	return none, fail{status: http.StatusNotFound, err: errors.New("no such source")}
}

func (s *Server) configureSource(w http.ResponseWriter, r *http.Request) (any, error) {
	src, err := sourceAs[backup.Configurable](s, r)
	if err != nil {
		return nil, err
	}
	values, err := read[map[string]string](w, r)
	if err != nil {
		return nil, err
	}
	return done, src.Configure(r.Context(), values)
}

func (s *Server) findConsoles(w http.ResponseWriter, r *http.Request) (any, error) {
	src, err := sourceAs[backup.Finder](s, r)
	if err != nil {
		return nil, err
	}
	values, err := read[map[string]string](w, r)
	if err != nil {
		return nil, err
	}
	found, err := src.Find(r.Context(), values)
	if found == nil {
		found = []backup.Found{}
	}
	return found, err
}

type lookupSetting struct {
	Enabled bool `json:"enabled"`
}

// lookup tells whether missing names and covers are looked up online.
func (s *Server) lookup(http.ResponseWriter, *http.Request) (any, error) {
	return struct {
		lookupSetting
		Platforms []string `json:"platforms"`
	}{lookupSetting{s.Store.Get().Lookup}, s.Backup.LookupPlatforms()}, nil
}

func (s *Server) setLookup(w http.ResponseWriter, r *http.Request) (any, error) {
	in, err := read[lookupSetting](w, r)
	if err != nil {
		return nil, err
	}
	return done, s.Backup.SetLookup(in.Enabled)
}

func (s *Server) listProfiles(w http.ResponseWriter, r *http.Request) (any, error) {
	src, err := sourceAs[backup.Profiled](s, r)
	if err != nil {
		return nil, err
	}
	values, err := read[map[string]string](w, r)
	if err != nil {
		return nil, err
	}
	all, err := src.Profiles(r.Context(), values)
	if all == nil {
		all = []backup.Profile{}
	}
	return all, err
}
