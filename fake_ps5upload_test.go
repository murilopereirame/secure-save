package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
)

// fakePS5 answers like ps5upload with a PS5 behind it.
type fakePS5 struct {
	mu       sync.Mutex
	Names    map[string]string            // title to name
	Files    map[string]map[string]string // save folder to its files
	Times    map[string]int64             // save folder to when it was written
	Running  string                       // title of the open game
	Off      bool                         // the console, not ps5upload
	Users    map[string]string            // user id to name
	Cut      bool                         // a list of everyone's saves does not fit
	Asked    int                          // how often the saves were listed
	Meddle   func(file string)            // called while a file is being read
	uploads  map[string][]byte
	Restored map[string][]byte // save folder to the zip put there
}

func (f *fakePS5) with(fn func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn()
}

func (f *fakePS5) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	q := r.URL.Query()
	answer := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	refuse := func(status int, text string) {
		w.WriteHeader(status)
		answer(map[string]string{"error": text})
	}
	if f.Off && (strings.HasPrefix(r.URL.Path, "/api/ps5/") || r.URL.Path == "/api/profile/info") {
		refuse(http.StatusBadGateway, "connect: timed out")
		return
	}
	switch route := r.Method + " " + r.URL.Path; route {
	case "GET /api/version":
		answer(map[string]string{"version": "0"})
	case "POST /api/discover":
		answer(map[string]any{"candidates": []any{
			map[string]any{"ip": "192.168.77.50", "hostname": "PS5-123", "likely_ps5": true},
			map[string]any{"ip": "192.168.77.9", "hostname": "printer"},
		}})
	case "GET /api/ps5/apps/installed":
		titles := []any{}
		for id, name := range f.Names {
			titles = append(titles, map[string]string{"title_id": id, "title_name": name})
		}
		answer(map[string]any{"titles": titles})
	case "GET /api/ps5/app-icon":
		io.WriteString(w, "\x89PNG\r\n\x1a\n")
	case "GET /api/ps5/process/list":
		answer(map[string]any{"processes": []any{map[string]string{"kind": "app", "title_id": f.Running}, map[string]string{"kind": "system"}}})
	case "GET /api/profile/info":
		users := []any{}
		for id, name := range f.Users {
			n, _ := strconv.ParseUint(id, 16, 32)
			users = append(users, map[string]any{"uid": n, "uid_hex": "0x" + strings.ToUpper(id), "username": name})
		}
		answer(map[string]any{"ok": true, "users": users})
	case "GET /api/ps5/saves/list":
		f.Asked++
		var only int32
		fmt.Sscan(q.Get("user_id"), &only)
		if f.Cut && only == 0 {
			answer(map[string]any{"saves": []any{}, "truncated": true})
			return
		}
		saves := []any{map[string]any{"title_id": "EMU", "user_id": 0, "path": "/data/emulator/cards", "mtime": 5, "size": 1}}
		for folder, files := range f.Files {
			var user uint32
			fmt.Sscanf(folder, "/user/home/%08x/", &user)
			if only != 0 && user != uint32(only) {
				continue
			}
			size := 0
			for _, c := range files {
				size += len(c)
			}
			saves = append(saves, map[string]any{"title_id": path.Base(folder), "user_id": int32(user), "path": folder, "mtime": f.Times[folder], "size": size, "kind": "ps5"})
		}
		answer(map[string]any{"saves": saves, "truncated": false})
	case "GET /api/ps5/list-dir":
		seen := map[string]bool{}
		entries := []any{}
		for folder, files := range f.Files {
			for name, content := range files {
				rest, ok := strings.CutPrefix(folder+"/"+name, q.Get("path")+"/")
				first, _, deeper := strings.Cut(rest, "/")
				if !ok || seen[first] {
					continue
				}
				seen[first] = true
				kind, size := "file", len(content)
				if deeper {
					kind, size = "dir", 0
				}
				entries = append(entries, map[string]any{"name": first, "kind": kind, "size": size, "mtime": f.Times[folder]})
			}
		}
		answer(map[string]any{"path": q.Get("path"), "entries": entries, "returned": len(entries), "total_scanned": len(entries)})
	case "GET /api/ps5/fs/get":
		for folder, files := range f.Files {
			if content, ok := files[strings.TrimPrefix(q.Get("path"), folder+"/")]; ok {
				io.WriteString(w, content)
				if f.Meddle != nil {
					f.Meddle(q.Get("path"))
				}
				return
			}
		}
		refuse(http.StatusNotFound, "no such file")
	case "GET /api/save-backup/note":
		var user uint32
		fmt.Sscan(q.Get("user_id"), &user)
		answer(map[string]string{"note": fmt.Sprintf(`{"ps5upload":"save-backup","user":"%08x"}`, user)})
	case "POST /api/files/upload":
		part, _, err := r.FormFile("file")
		if err != nil {
			refuse(http.StatusBadRequest, "malformed upload")
			return
		}
		b, _ := io.ReadAll(part)
		if f.uploads == nil {
			f.uploads = map[string][]byte{}
		}
		id := fmt.Sprint("up", len(f.uploads)+1)
		f.uploads[id] = b
		answer(map[string]any{"upload_id": id, "path": "/tmp/" + id + "/save.zip"})
	case "POST /api/save-backup/restore-file":
		var in struct {
			Zip  string `json:"zip"`
			Path string `json:"save_path"`
			User uint32 `json:"user_id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		b, ok := f.uploads[path.Base(path.Dir(in.Zip))]
		if _, known := f.Files[in.Path]; !ok || !known || !strings.Contains(in.Path, fmt.Sprintf("/%08x/", in.User)) {
			refuse(http.StatusBadGateway, "bad restore")
			return
		}
		if f.Restored == nil {
			f.Restored = map[string][]byte{}
		}
		f.Restored[in.Path] = b
		answer(map[string]bool{"ok": true})
	default:
		if id, ok := strings.CutPrefix(route, "DELETE /api/files/upload/"); ok {
			delete(f.uploads, id)
			answer(map[string]bool{"removed": true})
			return
		}
		refuse(http.StatusNotFound, "no route "+route)
	}
}
