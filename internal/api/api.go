// Package api serves the web page, its API and the API devices use to send and fetch saves.
package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path"
	"strings"
	"time"

	"github.com/murilopereirame/secure-save/internal/auth"
	"github.com/murilopereirame/secure-save/internal/backup"
	"github.com/murilopereirame/secure-save/internal/ps5"
	"github.com/murilopereirame/secure-save/internal/rclone"
	"github.com/murilopereirame/secure-save/internal/store"
)

const cookieName = "secure_save_session"

// Server holds what the handlers need. PS5 is nil without the ps5upload add-on.
type Server struct {
	Store        *store.Store
	Auth         *auth.Auth
	Backup       *backup.Service
	Rclone       *rclone.Client
	PS5          *ps5.Source
	Web          fs.FS
	MaxUpload    int64
	SecureCookie bool
}

// fail is an error with an HTTP status.
type fail struct {
	status int
	code   string
	err    error
}

func (f fail) Error() string { return f.err.Error() }
func (f fail) Unwrap() error { return f.err }

func bad(format string, a ...any) error {
	return fail{status: http.StatusBadRequest, err: fmt.Errorf(format, a...)}
}

type handler func(w http.ResponseWriter, r *http.Request) (any, error)

// Handler is the whole server.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	open := func(pattern string, h handler) { mux.Handle(pattern, respond(h)) }
	user := func(pattern string, h handler) { mux.Handle(pattern, respond(s.signedIn(h))) }
	device := func(pattern string, h deviceHandler) { mux.Handle(pattern, respond(s.withDevice(h))) }

	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "ok\n") })

	open("GET /api/session", s.session)
	open("POST /api/setup", s.setup)
	open("POST /api/login", s.login)
	open("POST /api/logout", s.logout)

	user("GET /api/status", s.status)
	user("POST /api/backup", s.backupNow)
	user("GET /api/games", s.games)
	user("GET /api/games/{platform}/{game}", s.game)
	user("GET /api/covers/{platform}/{game}", s.cover)
	user("GET /api/versions/{id}/download", s.download)
	user("POST /api/versions/{id}/restore", s.restore)
	user("GET /api/activity", s.activity)

	user("GET /api/providers", s.providers)
	user("GET /api/storage", s.storage)
	user("POST /api/storage", s.connect)
	user("POST /api/storage/test", s.testStorage)
	user("POST /api/storage/recovery", s.recovery)
	user("POST /api/remotes", s.createRemote)
	user("POST /api/remotes/{name}/answer", s.answerRemote)
	user("DELETE /api/remotes/{name}", s.deleteRemote)

	user("GET /api/devices", s.devices)
	user("POST /api/devices", s.addDevice)
	user("DELETE /api/devices/{id}", s.deleteDevice)
	if s.PS5 != nil {
		user("GET /api/ps5upload", s.ps5Status)
		user("PUT /api/ps5upload", s.ps5Choose)
		user("POST /api/ps5upload/discover", s.ps5Discover)
	}

	device("GET /api/v1/ping", s.devicePing)
	device("GET /api/v1/saves", s.deviceList)
	device("PUT /api/v1/saves/{game}/{profile}/{file}", s.deviceSend)
	device("GET /api/v1/versions/{id}", s.deviceFetch)
	device("PUT /api/v1/games/{game}/cover", s.deviceCover)

	mux.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, fail{status: http.StatusNotFound, err: errors.New("no such address")})
	})
	mux.HandleFunc("/", s.page)

	return headers(http.NewCrossOriginProtection().Handler(mux))
}

func headers(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self'; connect-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		if strings.HasPrefix(r.URL.Path, "/api/") {
			h.Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}

func respond(h handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		out, err := h(w, r)
		if err != nil {
			writeError(w, err)
			return
		}
		if out != nil {
			writeJSON(w, http.StatusOK, out)
		}
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, err error) {
	status, code := http.StatusBadGateway, ""
	var f fail
	var tooBig *http.MaxBytesError
	switch {
	case errors.As(err, &f):
		status, code = f.status, f.code
	case errors.As(err, &tooBig):
		status, err = http.StatusRequestEntityTooLarge, errors.New("that is too large")
	case errors.Is(err, auth.ErrThrottled):
		status = http.StatusTooManyRequests
	case errors.Is(err, auth.ErrWrong), errors.Is(err, auth.ErrCode):
		status = http.StatusForbidden
	case errors.Is(err, backup.ErrNeedsPassword):
		status, code = http.StatusConflict, "needs_password"
	case errors.Is(err, backup.ErrBusy), errors.Is(err, backup.ErrNoStorage), errors.Is(err, backup.ErrNotEmpty),
		errors.Is(err, backup.ErrNoRestore), errors.Is(err, auth.ErrDone):
		status = http.StatusConflict
	case errors.Is(err, backup.ErrNoVersion), errors.Is(err, os.ErrNotExist):
		status = http.StatusNotFound
	}
	writeJSON(w, status, map[string]string{"error": err.Error(), "code": code})
}

func read[T any](w http.ResponseWriter, r *http.Request) (T, error) {
	var v T
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	d.DisallowUnknownFields()
	if err := d.Decode(&v); err != nil {
		return v, bad("the request could not be read")
	}
	return v, nil
}

var done = map[string]bool{"ok": true}

func client(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// --- signing in ---

func token(r *http.Request) string {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return ""
	}
	return c.Value
}

func (s *Server) signedIn(h handler) handler {
	return func(w http.ResponseWriter, r *http.Request) (any, error) {
		if !s.Auth.Valid(token(r)) {
			return nil, fail{status: http.StatusUnauthorized, err: errors.New("sign in first")}
		}
		return h(w, r)
	}
}

func (s *Server) cookie(w http.ResponseWriter, r *http.Request, value string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name: cookieName, Value: value, Path: "/", Expires: expires,
		HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: s.SecureCookie || r.TLS != nil,
	})
}

func (s *Server) session(_ http.ResponseWriter, r *http.Request) (any, error) {
	if s.Auth.NeedsSetup() {
		return map[string]any{"state": "setup"}, nil
	}
	if !s.Auth.Valid(token(r)) {
		return map[string]any{"state": "signed_out"}, nil
	}
	return map[string]any{"state": "signed_in", "ps5upload": s.PS5 != nil}, nil
}

type credentials struct {
	Code     string `json:"code"`
	Username string `json:"username"`
	Password string `json:"password"`
}

func (s *Server) setup(w http.ResponseWriter, r *http.Request) (any, error) {
	in, err := read[credentials](w, r)
	if err != nil {
		return nil, err
	}
	if err := s.Auth.Setup(client(r), in.Code, in.Username, in.Password); err != nil {
		if errors.Is(err, auth.ErrCode) || errors.Is(err, auth.ErrDone) || errors.Is(err, auth.ErrThrottled) {
			return nil, err
		}
		return nil, bad("%w", err)
	}
	return s.start(w, r, strings.TrimSpace(in.Username), in.Password)
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) (any, error) {
	in, err := read[credentials](w, r)
	if err != nil {
		return nil, err
	}
	return s.start(w, r, strings.TrimSpace(in.Username), in.Password)
}

func (s *Server) start(w http.ResponseWriter, r *http.Request, username, password string) (any, error) {
	t, expires, err := s.Auth.Login(client(r), username, password)
	if err != nil {
		return nil, err
	}
	s.cookie(w, r, t, expires)
	return done, nil
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) (any, error) {
	if t := token(r); s.Auth.Valid(t) {
		if err := s.Auth.Logout(t); err != nil {
			return nil, err
		}
	}
	s.cookie(w, r, "", time.Unix(1, 0))
	return done, nil
}

// --- saves ---

func (s *Server) status(http.ResponseWriter, *http.Request) (any, error) {
	st := s.Store.Get()
	return struct {
		backup.Status
		Storage *store.Remote `json:"storage"`
	}{s.Backup.Status(), st.Remote}, nil
}

func (s *Server) backupNow(http.ResponseWriter, *http.Request) (any, error) {
	return done, s.Backup.BackupNow()
}

func (s *Server) games(http.ResponseWriter, *http.Request) (any, error) { return s.Backup.Games() }

type versionView struct {
	backup.Version
	Restorable bool `json:"restorable"`
}

func (s *Server) game(_ http.ResponseWriter, r *http.Request) (any, error) {
	games, err := s.Backup.Games()
	if err != nil {
		return nil, err
	}
	for _, g := range games {
		if g.Platform != r.PathValue("platform") || g.ID != r.PathValue("game") {
			continue
		}
		vs := []versionView{}
		for _, v := range s.Backup.Versions(g.Platform, g.ID, "") {
			vs = append(vs, versionView{v, s.Backup.CanRestore(v)})
		}
		return map[string]any{"game": g, "versions": vs}, nil
	}
	return nil, fail{status: http.StatusNotFound, err: errors.New("no such game")}
}

func (s *Server) cover(w http.ResponseWriter, r *http.Request) (any, error) {
	b, kind, err := s.Backup.Cover(r.PathValue("platform"), r.PathValue("game"))
	if err != nil {
		return nil, os.ErrNotExist
	}
	w.Header().Set("Content-Type", kind)
	w.Header().Set("Cache-Control", "private, max-age=3600")
	_, _ = w.Write(b)
	return nil, nil
}

func (s *Server) download(w http.ResponseWriter, r *http.Request) (any, error) {
	v, err := s.Backup.Version(r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	return nil, s.send(w, r, v)
}

// send streams a version. An error before the first byte is reported; one after it cuts the
// connection, so a half file never looks like a whole one.
func (s *Server) send(w http.ResponseWriter, r *http.Request, v backup.Version) error {
	out := &firstByte{w: w, begin: func() {
		h := w.Header()
		h.Set("Content-Type", "application/octet-stream")
		h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": v.File}))
		h.Set("X-Saved-At", fmt.Sprint(v.Saved.Unix()))
		if v.SHA256 != "" {
			h.Set("X-SHA256", v.SHA256)
		}
		if v.Size > 0 {
			h.Set("Content-Length", fmt.Sprint(v.Size))
		}
	}}
	err := s.Backup.Content(r.Context(), v, out)
	if err != nil && out.begun {
		slog.Warn("a download was cut off", "error", err)
		panic(http.ErrAbortHandler)
	}
	return err
}

type firstByte struct {
	w     io.Writer
	begin func()
	begun bool
}

func (f *firstByte) Write(b []byte) (int, error) {
	if !f.begun {
		f.begun = true
		f.begin()
	}
	return f.w.Write(b)
}

func (s *Server) restore(_ http.ResponseWriter, r *http.Request) (any, error) {
	return done, s.Backup.Restore(r.Context(), r.PathValue("id"))
}

func (s *Server) activity(http.ResponseWriter, *http.Request) (any, error) {
	runs := s.Store.Get().Runs
	if runs == nil {
		runs = []store.Run{}
	}
	return runs, nil
}

// --- storage ---

func (s *Server) providers(_ http.ResponseWriter, r *http.Request) (any, error) {
	return s.Rclone.Providers(r.Context())
}

func (s *Server) storage(http.ResponseWriter, *http.Request) (any, error) {
	st := s.Store.Get()
	var size int64
	vs := s.Backup.Versions("", "", "")
	for _, v := range vs {
		size += v.Added
	}
	return map[string]any{"remote": st.Remote, "versions": len(vs), "size": size}, nil
}

func (s *Server) createRemote(w http.ResponseWriter, r *http.Request) (any, error) {
	in, err := read[struct {
		Type       string            `json:"type"`
		Parameters map[string]string `json:"parameters"`
	}](w, r)
	if err != nil {
		return nil, err
	}
	name := backup.NewRemoteName()
	q, err := s.Rclone.Create(r.Context(), name, in.Type, in.Parameters)
	if err != nil {
		_ = s.Rclone.Delete(r.Context(), name)
		return nil, err
	}
	return map[string]any{"name": name, "question": q}, nil
}

// unused returns the remote named in the address, unless it is the one in use.
func (s *Server) unused(r *http.Request) (string, error) {
	name := r.PathValue("name")
	if used := s.Store.Get().Remote; !backup.ValidRemoteName(name) || (used != nil && used.Name == name) {
		return "", bad("that storage can't be changed")
	}
	return name, nil
}

func (s *Server) answerRemote(w http.ResponseWriter, r *http.Request) (any, error) {
	name, err := s.unused(r)
	if err != nil {
		return nil, err
	}
	in, err := read[struct {
		State  string `json:"state"`
		Result string `json:"result"`
	}](w, r)
	if err != nil {
		return nil, err
	}
	q, err := s.Rclone.Answer(r.Context(), name, in.State, in.Result)
	return map[string]any{"name": name, "question": q}, err
}

func (s *Server) deleteRemote(_ http.ResponseWriter, r *http.Request) (any, error) {
	name, err := s.unused(r)
	if err != nil {
		return nil, err
	}
	if s.Backup.Status().Phase == "moving" {
		return nil, backup.ErrBusy
	}
	return done, s.Rclone.Delete(r.Context(), name)
}

func (s *Server) connect(w http.ResponseWriter, r *http.Request) (any, error) {
	in, err := read[struct {
		Name     string `json:"name"`
		Type     string `json:"type"`
		Provider string `json:"provider"`
		Path     string `json:"path"`
		Password string `json:"password"`
	}](w, r)
	if err != nil {
		return nil, err
	}
	p, err := backup.CleanPath(in.Path)
	if err != nil {
		return nil, bad("%w", err)
	}
	if !backup.ValidRemoteName(in.Name) || in.Provider == "" || len(in.Provider) > 100 {
		return nil, bad("that storage was not set up here")
	}
	return done, s.Backup.Connect(r.Context(), store.Remote{Name: in.Name, Type: in.Type, Provider: in.Provider, Path: p}, in.Password)
}

func (s *Server) testStorage(_ http.ResponseWriter, r *http.Request) (any, error) {
	return done, s.Backup.Test(r.Context())
}

func (s *Server) recovery(w http.ResponseWriter, r *http.Request) (any, error) {
	in, err := read[credentials](w, r)
	if err != nil {
		return nil, err
	}
	st := s.Store.Get()
	if err := s.Auth.Check(client(r), st.Username, in.Password); err != nil {
		return nil, err
	}
	key, err := s.Backup.EncryptionPassword()
	if err != nil {
		return nil, err
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="secure-save-recovery.txt"`)
	fmt.Fprintf(w, `Secure Save recovery sheet, %s

Keep this somewhere safe and away from the server. Anyone who has it and can
sign in to your storage can read your saves.

Storage:              %s
Folder:               %s
Encryption password:  %s

To use these backups again, install Secure Save, connect the same storage and
folder, and enter the encryption password when it asks.

Without Secure Save: they are an ordinary restic repository. Connect the storage
in rclone as "storage", then run
  restic -r "rclone:storage:%s" snapshots
`, time.Now().UTC().Format("2006-01-02"), st.Remote.Provider, st.Remote.Path, key, st.Remote.Path)
	return nil, nil
}

// --- the ps5upload add-on ---

func (s *Server) ps5Status(_ http.ResponseWriter, r *http.Request) (any, error) {
	b, err := s.PS5.Client.Backups(r.Context())
	out := map[string]any{"online": err == nil, "console": s.PS5.Console(), "interval": b.Settings.Interval, "error": b.Status.LastError}
	if err != nil {
		out["error"] = err.Error()
	}
	return out, nil
}

func (s *Server) ps5Choose(w http.ResponseWriter, r *http.Request) (any, error) {
	in, err := read[struct {
		Console  string `json:"console"`
		Interval int    `json:"interval"`
	}](w, r)
	if err != nil {
		return nil, err
	}
	ip, err := netip.ParseAddr(strings.TrimSpace(in.Console))
	if err != nil || !ip.Is4() || !ip.IsPrivate() {
		return nil, bad("enter your PS5's address on your home network, such as 192.168.1.50")
	}
	if in.Interval < 5 || in.Interval > 1440 {
		return nil, bad("choose between 5 minutes and a day")
	}
	return done, s.PS5.Choose(r.Context(), ip.String(), in.Interval)
}

func (s *Server) ps5Discover(_ http.ResponseWriter, r *http.Request) (any, error) {
	found, err := s.PS5.Client.Discover(r.Context())
	if found == nil {
		found = []ps5.Found{}
	}
	return found, err
}

// --- the page ---

func (s *Server) page(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	if fi, err := fs.Stat(s.Web, name); name == "" || err != nil || fi.IsDir() {
		if strings.HasPrefix(name, "assets/") {
			http.NotFound(w, r)
			return
		}
		name = "index.html"
	}
	if strings.HasPrefix(name, "assets/") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
	http.ServeFileFS(w, r, s.Web, name)
}
