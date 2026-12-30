package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/murilopereirame/secure-save/internal/api"
	"github.com/murilopereirame/secure-save/internal/auth"
	"github.com/murilopereirame/secure-save/internal/backup"
	"github.com/murilopereirame/secure-save/internal/rclone"
	"github.com/murilopereirame/secure-save/internal/sources/ps5upload"
	"github.com/murilopereirame/secure-save/internal/store"
)

// The whole path with the real rclone and restic: two WebDAV servers stand in for cloud
// providers and fakePS5 for ps5upload.

// shelf is the smallest possible source.
type shelf struct{ broken atomic.Bool }

func (*shelf) Info() backup.Info { return backup.Info{ID: "shelf", Name: "Shelf", Platform: "ps3"} }

func (s *shelf) Offers(context.Context, bool) ([]backup.Offer, error) {
	if s.broken.Load() {
		return nil, errors.New("out of order")
	}
	return []backup.Offer{{
		Save: backup.Save{Game: "BLES00001", Profile: "slot1", File: "save-2026-01-01.zip", Saved: time.Unix(1767225600, 0)},
		Open: func(context.Context) (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader("a PS3 save")), nil
		},
	}}, nil
}

// catalog knows some games by id, and remembers which it was asked about.
type catalog struct {
	mu    sync.Mutex
	asked []string
}

func (*catalog) Platforms() []string { return []string{"xbox360", "ps3", "ps5"} }

func (c *catalog) Find(_ context.Context, games []string) (map[string]backup.Details, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.asked = append(c.asked, games...)
	cover := func(context.Context) ([]byte, error) { return []byte(onlineCover), nil }
	return map[string]backup.Details{
		"BLES00001": {Name: "A PS3 Game", Cover: cover},
		"4D5307E6":  {Name: "Not what the console said", Cover: cover},
	}, nil
}

func (c *catalog) used() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.asked) > 0
}

const (
	onlineCover = "\x89PNG\r\n\x1a\nfound"
	sentCover   = "\x89PNG\r\n\x1a\nsent"
)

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

	// ps5upload, and another service to pull from
	const folder = "/user/home/1a2b3c4d/savedata_prospero/PPSA01234"
	hourAgo := time.Now().Add(-time.Hour).Unix()
	console := &fakePS5{
		Names: map[string]string{"PPSA01234": "A PS5 Game"},
		Files: map[string]map[string]string{folder: {"sdimg_main": "a PS5 save", "main.bin": "key", "sce_sys/param.sfo": "info"}},
		Times: map[string]int64{folder: hourAgo},
	}
	engine := httptest.NewServer(console)
	t.Cleanup(engine.Close)
	shelf := &shelf{}
	catalog := &catalog{}

	// the app
	st, err := store.Open(t.TempDir(), strings.Repeat("s", 32))
	if err != nil {
		t.Fatal(err)
	}
	rc := &rclone.Client{URL: "http://" + rcAddr, User: "app", Pass: "rcpass", HTTP: http.DefaultClient}
	ps5 := &ps5upload.Source{HTTP: http.DefaultClient, Store: st}
	svc, err := backup.New(backup.Config{Store: st, Rclone: rc, ServeHost: "127.0.0.1", ResticBin: "restic", DataDir: t.TempDir(), Sources: []backup.Source{shelf, ps5}, Catalogs: []backup.Catalog{catalog}})
	if err != nil {
		t.Fatal(err)
	}
	a := auth.New(st)
	app := httptest.NewServer((&api.Server{Store: st, Auth: a, Backup: svc, Rclone: rc, MaxUpload: 1 << 20,
		Web: fstest.MapFS{"index.html": {Data: []byte("page")}}}).Handler())
	t.Cleanup(app.Close)
	go svc.Run(t.Context())

	jar, _ := cookiejar.New(nil)
	me := &browser{t, app.URL, &http.Client{Jar: jar}}
	stranger := &browser{t, app.URL, &http.Client{}}

	// signing in
	for _, p := range []string{"/api/status", "/api/games", "/api/providers", "/api/storage", "/api/devices", "/api/platforms", "/api/activity", "/api/sources", "/api/lookup", "/api/v1/ping", "/api/v1/saves"} {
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
		Profile     string
		ProfileName string `json:"profile_name"`
		ID, File    string
		Size        int64
		Restorable  bool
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
	if g.Game.Name != "An Xbox Game" || g.Game.PlatformName != "Xbox 360" || g.Versions[0].Restorable || g.Versions[0].Size != 6 {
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

	// a console type nobody thought of keeps the name it was given, also without its device
	var deck struct {
		Device struct {
			ID, Platform string
			PlatformName string `json:"platform_name"`
		}
	}
	for _, typed := range []string{"Steam Deck", "steam-deck"} {
		me.call(200, "POST", "/api/devices", map[string]string{"name": "Handheld", "platform": typed}, &deck)
		if deck.Device.Platform != "steam-deck" || deck.Device.PlatformName != "Steam Deck" {
			t.Fatalf("%+v", deck)
		}
		me.call(200, "DELETE", "/api/devices/"+deck.Device.ID, nil, nil)
	}
	me.call(400, "POST", "/api/devices", map[string]string{"name": "Handheld", "platform": "!?"}, nil)
	var platforms []backup.Platform
	me.call(200, "GET", "/api/platforms", nil, &platforms)
	if !slices.Contains(platforms, backup.Platform{ID: "steam-deck", Name: "Steam Deck"}) {
		t.Fatalf("%+v", platforms)
	}

	// the PS5, through ps5upload
	var sources []struct {
		ID                        string
		Ready, Configurable, Find bool
		Error                     string
	}
	me.call(200, "GET", "/api/sources", nil, &sources)
	if len(sources) != 2 || sources[0].Configurable || !sources[0].Ready || sources[1].Ready || !sources[1].Find || sources[1].Error != "" {
		t.Fatalf("%+v", sources)
	}
	var found []backup.Found
	me.call(200, "POST", "/api/sources/ps5upload/find", map[string]string{"url": engine.URL}, &found)
	if len(found) != 1 || found[0].Name != "PS5-123" {
		t.Fatalf("%+v", found)
	}
	me.call(404, "POST", "/api/sources/shelf/find", nil, nil)
	me.call(400, "PUT", "/api/sources/ps5upload", map[string]string{"url": engine.URL, "console": "8.8.8.8", "interval": "10"}, nil)
	me.call(400, "PUT", "/api/sources/ps5upload", map[string]string{"url": "ftp://x", "console": "192.168.1.50", "interval": "10"}, nil)
	console.with(func() { console.Off = true })
	me.call(502, "PUT", "/api/sources/ps5upload", map[string]string{"url": engine.URL, "console": "192.168.1.50", "interval": "10"}, nil)
	console.with(func() { console.Off = false })
	me.call(200, "PUT", "/api/sources/ps5upload", map[string]string{"url": engine.URL, "console": "192.168.1.50", "interval": "10"}, nil)
	me.call(200, "POST", "/api/backup", nil, nil)
	eventually(t, "the PS5 save", func() bool { return len(game("ps5/PPSA01234").Versions) == 1 })
	eventually(t, "the other service's save", func() bool { return len(game("ps3/BLES00001").Versions) == 1 })

	// names and covers the consoles did not send, once that is turned on
	if g := game("ps3/BLES00001").Game; g.Name != "BLES00001" || g.Cover || catalog.used() {
		t.Fatalf("looked up without being asked to: %+v", g)
	}
	me.call(200, "PUT", "/api/lookup", map[string]bool{"enabled": true}, nil)
	var lookup struct {
		Enabled   bool
		Platforms []string
	}
	me.call(200, "GET", "/api/lookup", nil, &lookup)
	if !lookup.Enabled || !slices.Equal(lookup.Platforms, []string{"PS3", "PS5", "Xbox 360"}) {
		t.Fatalf("%+v", lookup)
	}
	cover := func(id string) string {
		_, b, _ := me.raw("GET", "/api/covers/"+id, nil, nil)
		return string(b)
	}
	eventually(t, "a name and a cover from the internet", func() bool {
		g := game("ps3/BLES00001").Game
		return g.Name == "A PS3 Game" && g.Cover && cover("ps3/BLES00001") == onlineCover
	})
	eventually(t, "a cover for the Xbox game", func() bool { return cover("xbox360/4D5307E6") == onlineCover })
	if s, b, _ := stranger.raw("PUT", "/api/v1/games/4D5307E6/cover", key, strings.NewReader(sentCover)); s != 200 {
		t.Fatalf("%d %s", s, b)
	}
	if n := game("xbox360/4D5307E6").Game.Name; n != "An Xbox Game" || cover("xbox360/4D5307E6") != sentCover {
		t.Fatalf("the console's own name and cover must win: %q", n)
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
	if !p.Restorable || game("ps3/BLES00001").Versions[0].Restorable {
		t.Fatal("only the PS5 save can be put back")
	}

	// A save is only replaced once the one there now is stored.
	restore := func(want int) {
		t.Helper()
		eventually(t, "a quiet moment", idle)
		me.call(want, "POST", "/api/versions/"+p.ID+"/restore", nil, nil)
	}
	change := func(content string, at int64) {
		console.with(func() { console.Files[folder]["sdimg_main"], console.Times[folder] = content, at })
	}
	console.with(func() { console.Off = true })
	restore(502)
	console.with(func() { console.Off, console.Running = false, "PPSA01234" })
	restore(502)
	console.with(func() { console.Running = "" })
	change("just written", time.Now().Unix())
	restore(502)
	change("being written", hourAgo+60)
	console.with(func() {
		console.Meddle = func(string) { console.Files[folder]["main.bin"] = fmt.Sprint(time.Now().UnixNano()) }
	})
	restore(502)
	console.with(func() {
		if console.Restored != nil {
			t.Fatal("a save that was not backed up was replaced")
		}
		console.Meddle, console.Files[folder]["main.bin"] = nil, "key"
	})
	change("newer", hourAgo+120)
	restore(200)
	if n := len(game("ps5/PPSA01234").Versions); n != 2 {
		t.Fatalf("%d versions after restoring, wanted the replaced save too", n)
	}
	s, b, h := me.raw("GET", "/api/versions/"+p.ID+"/download", nil, nil)
	if s != 200 || !strings.Contains(h.Get("Content-Disposition"), "PPSA01234_user1a2b3c4d_") {
		t.Fatalf("download: %d %v", s, h)
	}
	console.with(func() {
		if !bytes.Equal(console.Restored[folder], b) || len(console.uploads) != 0 {
			t.Fatal("the PS5 got a different file back, or it was left behind")
		}
	})
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	inside := map[string]string{}
	for _, f := range z.File {
		r, _ := f.Open()
		c, _ := io.ReadAll(r)
		inside[f.Name] = string(c)
	}
	want := map[string]string{"PPSA01234/": "", "PPSA01234/sdimg_main": "a PS5 save", "PPSA01234/main.bin": "key", "PPSA01234/sce_sys/param.sfo": "info"}
	if !maps.Equal(inside, want) || !strings.Contains(z.Comment, `"user":"1a2b3c4d"`) {
		t.Fatalf("%v %q", inside, z.Comment)
	}

	// Everyone on the PS5 is backed up, or those that were chosen.
	const guest, guestOwn = "/user/home/f0000002/savedata_prospero/PPSA01234", "/user/home/f0000002/savedata/CUSA00002"
	console.with(func() {
		console.Users = map[string]string{"1a2b3c4d": "Alex", "f0000002": "Sam", "00000003": ""}
		console.Files[guest], console.Times[guest] = map[string]string{"sdimg_main": "Sam's"}, hourAgo
		console.Files[guestOwn], console.Times[guestOwn] = map[string]string{"sdimg_main": "Sam's PS4 save"}, hourAgo
		console.Cut = true
	})
	backUp := func() {
		t.Helper()
		eventually(t, "a quiet moment", idle)
		runs := func() (all []store.Run) { me.call(200, "GET", "/api/activity", nil, &all); return }
		before := runs()[0].Started
		me.call(200, "POST", "/api/backup", nil, nil)
		eventually(t, "a backup", func() bool { return runs()[0].Started.After(before) && idle() })
	}
	of := func(profile string) (n int, id, name string) {
		for _, v := range game("ps5/PPSA01234").Versions {
			if v.Profile == profile {
				n, id, name = n+1, v.ID, v.ProfileName
			}
		}
		return
	}
	backUp()
	if n, _, _ := of("f0000002"); n != 1 || len(game("ps5/CUSA00002").Versions) != 1 {
		t.Fatal("the second profile was not backed up")
	}
	eventually(t, "the names of the profiles", func() bool { _, _, a := of("1a2b3c4d"); _, _, b := of("f0000002"); return a == "Alex" && b == "Sam" })
	settings := map[string]string{"url": engine.URL, "console": "192.168.1.50", "interval": "10"}
	var profiles []backup.Profile
	me.call(200, "POST", "/api/sources/ps5upload/profiles", settings, &profiles)
	if !slices.Equal(profiles, []backup.Profile{{ID: "f0000002", Name: "Sam", Saves: 2}, {ID: "1a2b3c4d", Name: "Alex", Saves: 1}, {ID: "00000003"}}) {
		t.Fatalf("%+v", profiles)
	}
	me.call(404, "POST", "/api/sources/shelf/profiles", nil, nil)
	settings["profiles"] = "-"
	me.call(400, "PUT", "/api/sources/ps5upload", settings, nil)
	settings["profiles"] = "1a2b3c4d"
	me.call(200, "PUT", "/api/sources/ps5upload", settings, nil)
	console.with(func() {
		console.Cut = false
		console.Files[guest]["sdimg_main"], console.Times[guest] = "Sam's, newer", hourAgo+180
		console.Files[folder]["sdimg_main"], console.Times[folder] = "Alex's, newer", hourAgo+180
	})
	backUp()
	alex, _, _ := of("1a2b3c4d")
	sam, first, _ := of("f0000002")
	if alex != 3 || sam != 1 {
		t.Fatalf("%d and %d versions, wanted only Alex's to grow", alex, sam)
	}
	me.call(200, "POST", "/api/versions/"+first+"/restore", nil, nil)
	if sam, _, _ = of("f0000002"); sam != 2 {
		t.Fatal("a save of a profile that is not backed up was replaced without being stored")
	}

	// The PS5 is not asked every time, and may be off. One failing service does not stop the rest.
	eventually(t, "a quiet moment", idle)
	asked := 0
	console.with(func() { asked, console.Off = console.Asked, true })
	push(202, "4D5307E6/player2/save.bin", "someone else's")
	eventually(t, "player 2's save", func() bool { return len(game("xbox360/4D5307E6").Versions) == 3 && idle() })
	console.with(func() {
		if console.Asked != asked {
			t.Fatal("the PS5 was asked too soon")
		}
		console.Off = false
	})
	shelf.broken.Store(true)
	push(202, "4D5307E6/player3/save.bin", "a third")
	eventually(t, "player 3's save", func() bool { return len(game("xbox360/4D5307E6").Versions) == 4 })
	var status backup.Status
	eventually(t, "the failure to show", func() bool {
		me.call(200, "GET", "/api/status", nil, &status)
		return strings.Contains(status.Error, "Shelf: out of order")
	})
	shelf.broken.Store(false)
	me.call(200, "POST", "/api/backup", nil, nil)
	eventually(t, "the failure to clear", func() bool {
		status = backup.Status{}
		me.call(200, "GET", "/api/status", nil, &status)
		return status.Error == "" && status.Phase == "idle"
	})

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
	eventually(t, "a save after the move", func() bool { return len(game("xbox360/4D5307E6").Versions) == 5 })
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
	if n := len(fresh.Versions("", "", "")); n != 12 {
		t.Fatalf("%d versions on the new server, wanted 12", n)
	}
}
