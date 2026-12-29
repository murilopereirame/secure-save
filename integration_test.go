package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/murilopereirame/secure-save/internal/api"
	"github.com/murilopereirame/secure-save/internal/auth"
	"github.com/murilopereirame/secure-save/internal/backup"
	"github.com/murilopereirame/secure-save/internal/ps5"
	"github.com/murilopereirame/secure-save/internal/rclone"
	"github.com/murilopereirame/secure-save/internal/store"
)

// The whole path with the real rclone and restic: two WebDAV servers stand in for cloud
// providers and a small HTTP server for ps5upload.

const pass = "correct horse battery"

type browser struct {
	t    *testing.T
	url  string
	http *http.Client
}

func (b *browser) raw(method, path string, headers map[string]string, body io.Reader) (int, []byte, http.Header) {
	b.t.Helper()
	req, _ := http.NewRequest(method, b.url+path, body)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	res, err := b.http.Do(req)
	if err != nil {
		b.t.Fatal(err)
	}
	defer res.Body.Close()
	out, err := io.ReadAll(res.Body)
	if err != nil {
		b.t.Fatal(err)
	}
	return res.StatusCode, out, res.Header
}

func (b *browser) call(want int, method, path string, in any, out any) {
	b.t.Helper()
	var body io.Reader
	if in != nil {
		j, _ := json.Marshal(in)
		body = bytes.NewReader(j)
	}
	status, got, _ := b.raw(method, path, nil, body)
	if status != want {
		b.t.Fatalf("%s %s: %d, wanted %d: %s", method, path, status, want, got)
	}
	if out != nil {
		if err := json.Unmarshal(got, out); err != nil {
			b.t.Fatalf("%s %s: %v: %s", method, path, err, got)
		}
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(40 * time.Second); time.Now().Before(end); time.Sleep(150 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("waited too long for: %s", what)
}

func freePort(t *testing.T) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().String()
}

func start(t *testing.T, addr string, args ...string) {
	c := exec.Command("rclone", args...)
	c.Env = append(os.Environ(), "RCLONE_CONFIG="+filepath.Join(t.TempDir(), "rclone.conf"))
	c.Stderr = os.Stderr
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Process.Kill(); _ = c.Wait() })
	eventually(t, "rclone on "+addr, func() bool {
		conn, err := net.Dial("tcp", addr)
		if err == nil {
			conn.Close()
		}
		return err == nil
	})
}

func TestEverything(t *testing.T) {
	for _, bin := range []string{"rclone", "restic"} {
		if _, err := exec.LookPath(bin); err != nil {
			if os.Getenv("CI") != "" {
				t.Fatalf("%s is missing", bin)
			}
			t.Skipf("%s is not installed", bin)
		}
	}
	clouds := []string{t.TempDir(), t.TempDir()}
	davs := make([]string, 2)
	for i, dir := range clouds {
		davs[i] = freePort(t)
		start(t, davs[i], "serve", "webdav", dir, "--addr", davs[i], "--user", "u", "--pass", "p")
	}
	rcAddr := freePort(t)
	start(t, rcAddr, "rcd", "--rc-addr", rcAddr, "--rc-user", "app", "--rc-pass", "rcpass")

	// ps5upload
	saves, restores := t.TempDir(), t.TempDir()
	zipName := "PPSA01234_user1a2b3c4d_2026-12-01_101500.zip"
	var restored atomic.Value
	var passes atomic.Int64
	fake := http.NewServeMux()
	fake.HandleFunc("GET /api/save-backup", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `{"settings":{"enabled":true,"interval_minutes":10},"status":{"running":false,"last_at":%d,"last_error":null}}`, passes.Load())
	})
	fake.HandleFunc("PUT /api/save-backup", func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "{}") })
	fake.HandleFunc("POST /api/save-backup/run", func(w http.ResponseWriter, _ *http.Request) {
		passes.Add(1)
		w.WriteHeader(http.StatusAccepted)
		io.WriteString(w, "{}")
	})
	fake.HandleFunc("GET /api/ps5/apps/installed", func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `{"titles":[{"title_id":"PPSA01234","title_name":"A PS5 Game"}]}`)
	})
	fake.HandleFunc("GET /api/ps5/app-icon", func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "\x89PNG\r\n\x1a\n") })
	fake.HandleFunc("GET /api/ps5/saves/list", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `{"saves":[{"title_id":"PPSA01234","user_id":%d,"path":"/user/home/1a2b3c4d/savedata_prospero/PPSA01234","size":1,"mtime":1,"kind":"ps5"}]}`, 0x1a2b3c4d)
	})
	fake.HandleFunc("POST /api/save-backup/restore-file", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Zip  string `json:"zip"`
			Path string `json:"save_path"`
			User uint32 `json:"user_id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		b, _ := os.ReadFile(in.Zip)
		restored.Store(b)
		if in.User != 0x1a2b3c4d || !strings.HasSuffix(in.Path, "PPSA01234") {
			w.WriteHeader(http.StatusBadRequest)
		}
		io.WriteString(w, `{"ok":true}`)
	})
	ps5upload := httptest.NewServer(fake)
	t.Cleanup(ps5upload.Close)

	// the app
	st, err := store.Open(t.TempDir(), strings.Repeat("s", 32))
	if err != nil {
		t.Fatal(err)
	}
	rc := &rclone.Client{URL: "http://" + rcAddr, User: "app", Pass: "rcpass", HTTP: http.DefaultClient}
	src := &ps5.Source{Client: &ps5.Client{URL: ps5upload.URL, HTTP: http.DefaultClient}, Store: st, SavesDir: saves, RestoreDir: restores}
	svc, err := backup.New(backup.Config{Store: st, Rclone: rc, ServeHost: "127.0.0.1", ResticBin: "restic", DataDir: t.TempDir(), Sources: []backup.Source{src}})
	if err != nil {
		t.Fatal(err)
	}
	a := auth.New(st)
	app := httptest.NewServer((&api.Server{Store: st, Auth: a, Backup: svc, Rclone: rc, PS5: src, MaxUpload: 1 << 20,
		Web: fstest.MapFS{"index.html": {Data: []byte("page")}}}).Handler())
	t.Cleanup(app.Close)
	go svc.Run(t.Context())

	jar, _ := cookiejar.New(nil)
	me := &browser{t, app.URL, &http.Client{Jar: jar}}
	stranger := &browser{t, app.URL, &http.Client{}}

	// signing in
	for _, p := range []string{"/api/status", "/api/games", "/api/providers", "/api/storage", "/api/devices", "/api/activity", "/api/ps5upload", "/api/v1/ping", "/api/v1/saves"} {
		stranger.call(401, "GET", p, nil, nil)
	}
	stranger.call(403, "POST", "/api/setup", map[string]string{"code": "no", "username": "me", "password": pass}, nil)
	me.call(200, "POST", "/api/setup", map[string]string{"code": a.SetupCode(), "username": "me", "password": pass}, nil)
	if s, _, _ := me.raw("POST", "/api/backup", map[string]string{"Origin": "http://evil.example"}, nil); s != 403 {
		t.Fatalf("another site could press the button: %d", s)
	}

	// a console that pushes its own saves, before any storage is connected
	var added struct{ Key string }
	me.call(200, "POST", "/api/devices", map[string]string{"name": "Living room 360", "platform": "xbox360"}, &added)
	key := map[string]string{"X-Device-Key": added.Key}
	push := func(want int, path, content string) string {
		t.Helper()
		s, b, _ := stranger.raw("PUT", "/api/v1/saves/"+path, key, strings.NewReader(content))
		if s != want {
			t.Fatalf("PUT %s: %d %s", path, s, b)
		}
		return string(b)
	}
	push(202, "4D5307E6/player1/save.bin?name=An+Xbox+Game&saved=1700000000", "first")
	push(400, "4D5307E6/player1/..%2F..%2Fetc", "x")
	push(400, "bad%2Cgame/player1/save.bin", "x")
	push(400, "4D5307E6/player1/empty.bin", "")
	push(413, "4D5307E6/player1/big.bin", strings.Repeat("x", 1<<20+1))
	if got := push(200, "4D5307E6/player1/save.bin?saved=1700000100", "first"); !strings.Contains(got, "unchanged") {
		t.Fatal(got)
	}

	// storage
	var providers []rclone.Provider
	me.call(200, "GET", "/api/providers", nil, &providers)
	if len(providers) < 40 {
		t.Fatalf("only %d providers", len(providers))
	}
	for _, p := range providers {
		if p.Prefix == "local" || p.Prefix == "alias" {
			t.Fatalf("%s must not be offered", p.Prefix)
		}
	}
	me.call(502, "POST", "/api/remotes", map[string]any{"type": "local"}, nil)
	me.call(502, "POST", "/api/remotes", map[string]any{"type": "webdav", "parameters": map[string]string{"bearer_token_command": "id"}}, nil)
	remote := func(i int, folder string) map[string]string {
		var out struct {
			Name     string
			Question any
		}
		me.call(200, "POST", "/api/remotes", map[string]any{"type": "webdav", "parameters": map[string]string{
			"url": "http://" + davs[i], "vendor": "other", "user": "u", "pass": "p"}}, &out)
		if out.Question != nil {
			t.Fatalf("unexpected question %v", out.Question)
		}
		return map[string]string{"name": out.Name, "type": "webdav", "provider": "WebDAV", "path": folder}
	}
	me.call(400, "POST", "/api/storage", map[string]string{"name": "r000000000000", "provider": "x", "path": "../up"}, nil)
	me.call(200, "POST", "/api/storage", remote(0, "secure-save"), nil)

	type version struct {
		ID, File   string
		Size       int64
		Restorable bool
	}
	game := func(id string) (out struct {
		Game     backup.Game
		Versions []version
	}) {
		s, b, _ := me.raw("GET", "/api/games/"+id, nil, nil)
		if s == 200 {
			_ = json.Unmarshal(b, &out)
		}
		return
	}
	eventually(t, "the Xbox save", func() bool { return len(game("xbox360/4D5307E6").Versions) == 1 })
	push(202, "4D5307E6/player1/save.bin?saved=1700000200", "second")
	eventually(t, "its second version", func() bool { return len(game("xbox360/4D5307E6").Versions) == 2 })
	push(200, "4D5307E6/player1/save.bin?saved=1700000300", "second")
	g := game("xbox360/4D5307E6")
	if g.Game.Name != "An Xbox Game" || g.Versions[0].Restorable || g.Versions[0].Size != 6 {
		t.Fatalf("%+v", g)
	}
	me.call(409, "POST", "/api/versions/"+g.Versions[0].ID+"/restore", nil, nil)

	// the console fetches a save back, and only its own platform's
	var list struct {
		Saves []struct {
			ID    string
			Saved int64
		}
	}
	_, b, _ := stranger.raw("GET", "/api/v1/saves?game=4D5307E6", key, nil)
	_ = json.Unmarshal(b, &list)
	if len(list.Saves) != 2 || list.Saves[0].Saved != 1700000200 {
		t.Fatalf("%s", b)
	}
	if s, b, _ := stranger.raw("GET", "/api/v1/versions/"+list.Saves[1].ID, key, nil); s != 200 || string(b) != "first" {
		t.Fatalf("%d %q", s, b)
	}
	me.call(200, "POST", "/api/devices", map[string]string{"name": "PS2", "platform": "ps2"}, &added)
	other := map[string]string{"Authorization": "Bearer " + added.Key}
	if s, _, _ := stranger.raw("GET", "/api/v1/versions/"+list.Saves[1].ID, other, nil); s != 404 {
		t.Fatalf("a PS2 read an Xbox save: %d", s)
	}

	// ps5upload
	me.call(400, "PUT", "/api/ps5upload", map[string]any{"console": "8.8.8.8", "interval": 10}, nil)
	me.call(200, "PUT", "/api/ps5upload", map[string]any{"console": "192.168.1.50", "interval": 10}, nil)
	var z bytes.Buffer
	zw := zip.NewWriter(&z)
	f, _ := zw.Create("PPSA01234/sdimg")
	io.WriteString(f, "a PS5 save")
	zw.Close()
	file := filepath.Join(saves, "PPSA01234", zipName)
	_ = os.MkdirAll(filepath.Dir(file), 0o755)
	if err := os.WriteFile(file, z.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(file, time.Now(), time.Now().Add(-time.Minute))
	me.call(200, "POST", "/api/backup", nil, nil)
	eventually(t, "the PS5 save", func() bool { return len(game("ps5/PPSA01234").Versions) == 1 })
	if passes.Load() != 1 {
		t.Fatal("ps5upload was not asked for new saves")
	}
	idle := func() bool {
		var s backup.Status
		me.call(200, "GET", "/api/status", nil, &s)
		if s.Error != "" {
			t.Fatal(s.Error)
		}
		return s.Phase == "idle"
	}
	eventually(t, "the end of the run", idle)
	p := game("ps5/PPSA01234").Versions[0]
	if !p.Restorable {
		t.Fatal("a PS5 save must be restorable")
	}
	me.call(200, "POST", "/api/versions/"+p.ID+"/restore", nil, nil)
	if got, _ := restored.Load().([]byte); !bytes.Equal(got, z.Bytes()) {
		t.Fatal("the PS5 got a different file back")
	}
	if left, _ := os.ReadDir(restores); len(left) != 0 {
		t.Fatal("the restored file was left behind")
	}
	s, b, h := me.raw("GET", "/api/versions/"+p.ID+"/download", nil, nil)
	if s != 200 || !bytes.Equal(b, z.Bytes()) || !strings.Contains(h.Get("Content-Disposition"), zipName) {
		t.Fatalf("download: %d %v", s, h)
	}

	// moving to another provider
	_ = os.Mkdir(filepath.Join(clouds[1], "photos"), 0o755)
	if err := os.WriteFile(filepath.Join(clouds[1], "photos", "holiday.jpg"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	eventually(t, "a quiet moment", idle)
	me.call(409, "POST", "/api/storage", map[string]string{"name": remote(1, "x")["name"], "type": "webdav", "provider": "WebDAV", "path": "photos"}, nil)
	target := remote(1, "backups/saves")
	target["provider"] = "Second"
	me.call(200, "POST", "/api/storage", target, nil)
	eventually(t, "the move", func() bool {
		return idle() && st.Get().Remote.Provider == "Second"
	})
	if _, err := os.Stat(filepath.Join(clouds[0], "secure-save", "config")); err != nil {
		t.Fatal("the old copy is gone")
	}
	me.call(200, "POST", "/api/storage/test", nil, nil)
	push(202, "4D5307E6/player1/save.bin?saved=1700000400", "third")
	eventually(t, "a save after the move", func() bool { return len(game("xbox360/4D5307E6").Versions) == 3 })
	if s, b, _ := stranger.raw("GET", "/api/v1/versions/"+list.Saves[1].ID, key, nil); s != 200 || string(b) != "first" {
		t.Fatalf("an old version after the move: %d %q", s, b)
	}

	// the recovery sheet opens the backup on a new server
	me.call(403, "POST", "/api/storage/recovery", map[string]string{"password": "wrong"}, nil)
	_, sheet, _ := me.raw("POST", "/api/storage/recovery", nil, strings.NewReader(`{"password":"`+pass+`"}`))
	_, after, _ := strings.Cut(string(sheet), "Encryption password:")
	password := strings.Fields(after)[0]
	st2, _ := store.Open(t.TempDir(), strings.Repeat("n", 32))
	eventually(t, "a quiet moment", idle)
	fresh, err := backup.New(backup.Config{Store: st2, Rclone: rc, ServeHost: "127.0.0.1", ResticBin: "restic", DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	r := remote(1, "backups/saves")
	again := store.Remote{Name: r["name"], Type: "webdav", Provider: "WebDAV", Path: r["path"]}
	if err := fresh.Connect(t.Context(), again, ""); err != backup.ErrNeedsPassword {
		t.Fatalf("without the password: %v", err)
	}
	if err := fresh.Connect(t.Context(), again, "not it"); err == nil {
		t.Fatal("a wrong password was accepted")
	}
	if err := fresh.Connect(t.Context(), again, password); err != nil {
		t.Fatal(err)
	}
	if n := len(fresh.Versions("", "", "")); n != 4 {
		t.Fatalf("%d versions on the new server, wanted 4", n)
	}
}
