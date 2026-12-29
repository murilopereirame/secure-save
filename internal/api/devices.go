package api

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/murilopereirame/secure-save/internal/auth"
	"github.com/murilopereirame/secure-save/internal/backup"
	"github.com/murilopereirame/secure-save/internal/store"
)

const (
	keyPrefix  = "ss_"
	maxDevices = 50
	maxCover   = 2 << 20
)

type deviceView struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	Platform     string    `json:"platform"`
	PlatformName string    `json:"platform_name"`
	Created      time.Time `json:"created"`
	LastSeen     time.Time `json:"last_seen,omitzero"`
}

func view(d store.Device, platforms map[string]string) deviceView {
	return deviceView{d.ID, d.Name, d.Platform, backup.PlatformName(platforms, d.Platform), d.Created, d.LastSeen}
}

func (s *Server) devices(http.ResponseWriter, *http.Request) (any, error) {
	st := s.Store.Get()
	out := []deviceView{}
	for _, d := range st.Devices {
		out = append(out, view(d, st.Platforms))
	}
	return out, nil
}

func (s *Server) platforms(http.ResponseWriter, *http.Request) (any, error) {
	return backup.Platforms(s.Store.Get().Platforms), nil
}

func hashKey(key string) string {
	h := sha256.Sum256([]byte(key))
	return hex.EncodeToString(h[:])
}

func (s *Server) addDevice(w http.ResponseWriter, r *http.Request) (any, error) {
	in, err := read[struct {
		Name     string `json:"name"`
		Platform string `json:"platform"`
	}](w, r)
	if err != nil {
		return nil, err
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 60 {
		return nil, bad("enter a name of at most 60 characters")
	}
	p, err := backup.ParsePlatform(in.Platform)
	if err != nil {
		return nil, bad("%w", err)
	}
	key := keyPrefix + auth.Token(20)
	d := store.Device{ID: auth.Token(8), Name: in.Name, Platform: p.ID, Hash: hashKey(key), Created: time.Now().UTC()}
	err = s.Store.Update(func(st *store.State) error {
		if len(st.Devices) >= maxDevices {
			return bad("remove a device first")
		}
		st.Devices = append(st.Devices, d)
		// Keep the name even when the device is removed, as its saves stay. An id typed again
		// is not a better name than the one there is.
		if p.Name != p.ID && backup.PlatformName(nil, p.ID) == p.ID {
			if st.Platforms == nil {
				st.Platforms = map[string]string{}
			}
			st.Platforms[p.ID] = p.Name
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"device": view(d, s.Store.Get().Platforms), "key": key}, nil
}

func (s *Server) deleteDevice(_ http.ResponseWriter, r *http.Request) (any, error) {
	return done, s.Store.Update(func(st *store.State) error {
		st.Devices = slices.DeleteFunc(st.Devices, func(d store.Device) bool { return d.ID == r.PathValue("id") })
		return nil
	})
}

type deviceHandler func(w http.ResponseWriter, r *http.Request, d store.Device) (any, error)

// withDevice lets a request in with a device key. A device only ever sees its own platform.
func (s *Server) withDevice(h deviceHandler) handler {
	return func(w http.ResponseWriter, r *http.Request) (any, error) {
		key, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok {
			key = r.Header.Get("X-Device-Key")
		}
		want := []byte(hashKey(strings.TrimSpace(key)))
		var found *store.Device
		for _, d := range s.Store.Get().Devices {
			if subtle.ConstantTimeCompare(want, []byte(d.Hash)) == 1 {
				found = &d
			}
		}
		if found == nil {
			return nil, fail{status: http.StatusUnauthorized, err: errors.New("unknown device key")}
		}
		if time.Since(found.LastSeen) > time.Minute {
			_ = s.Store.Update(func(st *store.State) error {
				for i := range st.Devices {
					if st.Devices[i].ID == found.ID {
						st.Devices[i].LastSeen = time.Now().UTC().Truncate(time.Second)
					}
				}
				return nil
			})
		}
		return h(w, r, *found)
	}
}

func (s *Server) devicePing(_ http.ResponseWriter, _ *http.Request, d store.Device) (any, error) {
	return map[string]any{"device": d.Name, "platform": d.Platform, "time": time.Now().Unix()}, nil
}

func unixTime(v string) (time.Time, error) {
	if v == "" {
		return time.Now(), nil
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return time.Time{}, bad("saved must be a Unix time in seconds")
	}
	return time.Unix(n, 0), nil
}

func (s *Server) deviceSend(w http.ResponseWriter, r *http.Request, d store.Device) (any, error) {
	saved, err := unixTime(r.URL.Query().Get("saved"))
	if err != nil {
		return nil, err
	}
	save := backup.Save{
		Platform: d.Platform, Game: r.PathValue("game"), Profile: r.PathValue("profile"), File: r.PathValue("file"),
		Saved: saved, Source: "device",
	}
	if err := save.Validate(); err != nil {
		return nil, bad("%w", err)
	}
	added, err := s.Backup.Receive(save, http.MaxBytesReader(w, r.Body, s.MaxUpload))
	if errors.Is(err, backup.ErrEmpty) {
		return nil, bad("%w", err)
	}
	if err != nil {
		return nil, err
	}
	if err := s.Backup.SetName(save.Platform, save.Game, r.URL.Query().Get("name")); err != nil {
		return nil, err
	}
	if !added {
		return map[string]string{"result": "unchanged"}, nil
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"result": "accepted"})
	return nil, nil
}

func (s *Server) deviceList(_ http.ResponseWriter, r *http.Request, d store.Device) (any, error) {
	q := r.URL.Query()
	type item struct {
		ID      string `json:"id"`
		Game    string `json:"game"`
		Profile string `json:"profile"`
		File    string `json:"file"`
		Saved   int64  `json:"saved"`
		Size    int64  `json:"size"`
		SHA256  string `json:"sha256,omitempty"`
	}
	out := []item{}
	for _, v := range s.Backup.Versions(d.Platform, q.Get("game"), q.Get("profile")) {
		out = append(out, item{v.ID, v.Game, v.Profile, v.File, v.Saved.Unix(), v.Size, v.SHA256})
	}
	return map[string]any{"saves": out}, nil
}

func (s *Server) deviceFetch(w http.ResponseWriter, r *http.Request, d store.Device) (any, error) {
	v, err := s.Backup.Version(r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	if v.Platform != d.Platform {
		return nil, backup.ErrNoVersion
	}
	return nil, s.send(w, r, v)
}

func (s *Server) deviceCover(w http.ResponseWriter, r *http.Request, d store.Device) (any, error) {
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxCover))
	if err != nil {
		return nil, err
	}
	if err := s.Backup.SetCover(d.Platform, r.PathValue("game"), b); err != nil {
		return nil, bad("%w", err)
	}
	return done, nil
}
