package ps5upload

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/murilopereirame/secure-save/internal/backup"
)

// Client is a ps5upload engine.
type Client struct {
	URL  string
	HTTP *http.Client
}

var (
	errOffline = errors.New("no answer from ps5upload: check its address, and that it is running")
	errConsole = errors.New("the PS5 is not answering: turn it on, with the ps5upload payload running")
)

// patience is how long to wait for an answer that needs no copying.
const patience = 90 * time.Second

func (c *Client) send(ctx context.Context, method, path string, query url.Values, kind string, body io.Reader) (*http.Response, error) {
	u := strings.TrimRight(c.URL, "/") + path
	if query != nil {
		u += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return nil, err
	}
	if kind != "" {
		req.Header.Set("Content-Type", kind)
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		if context.Cause(ctx) == context.Canceled {
			return nil, ctx.Err()
		}
		if errors.Is(err, errNotHome) {
			return nil, backup.Invalid("the address of ps5upload must be on your home network")
		}
		slog.Info("no answer from ps5upload", "error", err)
		return nil, errOffline
	}
	if res.StatusCode == http.StatusOK {
		return res, nil
	}
	defer res.Body.Close()
	var e struct {
		Error string `json:"error"`
	}
	b, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	if json.Unmarshal(b, &e) != nil || e.Error == "" {
		e.Error = res.Status
	}
	return nil, &refusal{res.StatusCode, e.Error}
}

// refusal is an error ps5upload answered with.
type refusal struct {
	status int
	text   string
}

func (r *refusal) Error() string { return r.text }

func (c *Client) do(ctx context.Context, method, path string, query url.Values, in, out any) error {
	var body io.Reader
	kind := ""
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body, kind = bytes.NewReader(b), "application/json"
	}
	res, err := c.send(ctx, method, path, query, kind, body)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if out == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(res.Body, 32<<20)).Decode(out)
}

func (c *Client) get(ctx context.Context, path string, query url.Values, out any) error {
	ctx, cancel := context.WithTimeout(ctx, patience)
	defer cancel()
	return c.do(ctx, http.MethodGet, path, query, nil, out)
}

// Alive reports whether ps5upload itself answers.
func (c *Client) Alive(ctx context.Context) error { return c.get(ctx, "/api/version", nil, nil) }

type candidate struct {
	IP     string `json:"ip"`
	Name   string `json:"hostname"`
	Likely bool   `json:"likely_ps5"`
	Ready  bool   `json:"payload_port_open"`
}

// Discover looks for consoles.
func (c *Client) Discover(ctx context.Context) ([]candidate, error) {
	ctx, cancel := context.WithTimeout(ctx, patience)
	defer cancel()
	var out struct {
		Candidates []candidate `json:"candidates"`
	}
	err := c.do(ctx, http.MethodPost, "/api/discover", nil, map[string]any{"ask_consoles": true}, &out)
	return out.Candidates, err
}

// Titles maps the title ids on the console to the games' names.
func (c *Client) Titles(ctx context.Context, console string) (map[string]string, error) {
	var out struct {
		Titles []struct {
			ID     string `json:"title_id"`
			Name   string `json:"title_name"`
			SaveID string `json:"save_title_id"`
		} `json:"titles"`
	}
	if err := c.get(ctx, "/api/ps5/apps/installed", url.Values{"addr": {console}}, &out); err != nil {
		return nil, err
	}
	names := map[string]string{}
	for _, t := range out.Titles {
		if t.Name == "" || t.Name == t.ID {
			continue
		}
		names[t.ID] = t.Name
		if t.SaveID != "" && names[t.SaveID] == "" {
			names[t.SaveID] = t.Name
		}
	}
	return names, nil
}

// Cover fetches a game's picture.
func (c *Client) Cover(ctx context.Context, console, title string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, patience)
	defer cancel()
	res, err := c.send(ctx, http.MethodGet, "/api/ps5/app-icon", url.Values{"addr": {console}, "title_id": {title}, "size": {"384"}}, "", nil)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	return io.ReadAll(io.LimitReader(res.Body, 8<<20))
}

// entry is a save folder on the console.
type entry struct {
	Title string `json:"title_id"`
	User  int64  `json:"user_id"`
	Path  string `json:"path"`
	Size  int64  `json:"size"`
	Time  int64  `json:"mtime"`
}

// profile is how the owner of a save is known here, and in the folder names on the console.
func (e entry) profile() string { return fmt.Sprintf("%08x", uint32(e.User)) }

// Saves lists the save folders on the console.
func (c *Client) Saves(ctx context.Context, console string) ([]entry, error) {
	all, cut, err := c.saves(ctx, console, 0)
	if err != nil || !cut {
		return all, err
	}
	// Too many for one answer, which would leave out whole users: ask for each.
	users, err := c.Users(ctx, console)
	if err != nil {
		return nil, err
	}
	all = nil
	for u := range users {
		n, err := strconv.ParseUint(u, 16, 32)
		if err != nil {
			return nil, err
		}
		some, cut, err := c.saves(ctx, console, uint32(n))
		if err != nil {
			return nil, err
		}
		if cut {
			return nil, errors.New("the PS5 has too many saves for ps5upload to list them all")
		}
		all = append(all, some...)
	}
	return all, nil
}

// saves lists the save folders of a user, or of everyone for 0. cut means that some are missing.
func (c *Client) saves(ctx context.Context, console string, user uint32) (all []entry, cut bool, err error) {
	var out struct {
		Saves     []entry `json:"saves"`
		Truncated bool    `json:"truncated"`
	}
	// ps5upload reads the id as a signed number.
	err = c.get(ctx, "/api/ps5/saves/list", url.Values{"addr": {console}, "user_id": {fmt.Sprint(int32(user))}}, &out)
	return out.Saves, out.Truncated, err
}

// Users maps the users on the console to their names. A name may be empty.
func (c *Client) Users(ctx context.Context, console string) (map[string]string, error) {
	var out struct {
		Users []struct {
			ID   uint32 `json:"uid"`
			Name string `json:"username"`
		} `json:"users"`
	}
	if err := c.get(ctx, "/api/profile/info", url.Values{"addr": {console}}, &out); err != nil {
		return nil, err
	}
	names := map[string]string{}
	for _, u := range out.Users {
		names[fmt.Sprintf("%08x", u.ID)] = strings.TrimSpace(u.Name)
	}
	return names, nil
}

// Running tells which games and apps are open.
func (c *Client) Running(ctx context.Context, console string) (map[string]bool, error) {
	var out struct {
		Processes []struct {
			Kind  string `json:"kind"`
			Title string `json:"title_id"`
		} `json:"processes"`
	}
	if err := c.get(ctx, "/api/ps5/process/list", url.Values{"addr": {console}}, &out); err != nil {
		return nil, err
	}
	running := map[string]bool{}
	for _, p := range out.Processes {
		if p.Kind == "app" && p.Title != "" {
			running[strings.ToUpper(p.Title)] = true
		}
	}
	return running, nil
}

// file is something in a folder on the console.
type file struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
	Size int64  `json:"size"`
	Time int64  `json:"mtime"`
}

// List reads a whole folder.
func (c *Client) List(ctx context.Context, console, folder string) ([]file, error) {
	const page = 256
	var all []file
	for offset := 0; ; {
		var out struct {
			Entries  []file `json:"entries"`
			Returned int    `json:"returned"`
			Scanned  int    `json:"total_scanned"`
		}
		q := url.Values{"addr": {console}, "path": {folder}, "offset": {fmt.Sprint(offset)}, "limit": {fmt.Sprint(page)}}
		if err := c.get(ctx, "/api/ps5/list-dir", q, &out); err != nil {
			return nil, err
		}
		all = append(all, out.Entries...)
		offset += out.Returned
		if out.Returned == 0 || offset >= out.Scanned {
			return all, nil
		}
	}
}

// Read opens a file on the console.
func (c *Client) Read(ctx context.Context, console, path string) (io.ReadCloser, error) {
	res, err := c.send(ctx, http.MethodGet, "/api/ps5/fs/get", url.Values{"addr": {console}, "path": {path}}, "", nil)
	if err != nil {
		return nil, err
	}
	return res.Body, nil
}

// Note is what a backup's zip must carry as its comment, so ps5upload knows whose save it is.
func (c *Client) Note(ctx context.Context, console string, user uint32) (string, error) {
	var out struct {
		Note string `json:"note"`
	}
	err := c.get(ctx, "/api/save-backup/note", url.Values{"addr": {console}, "user_id": {fmt.Sprint(user)}}, &out)
	return out.Note, err
}

// Upload hands ps5upload a file. It answers with an id, and where the file is on its side.
func (c *Client) Upload(ctx context.Context, name string, content func(io.Writer) error) (id, path string, err error) {
	r, w := io.Pipe()
	form := multipart.NewWriter(w)
	go func() {
		part, err := form.CreateFormFile("file", name)
		if err == nil {
			err = content(part)
		}
		if err == nil {
			err = form.Close()
		}
		w.CloseWithError(err)
	}()
	defer r.Close()
	sent := &remember{Reader: r}
	res, err := c.send(ctx, http.MethodPost, "/api/files/upload", nil, form.FormDataContentType(), sent)
	if err != nil {
		if sent.err != nil {
			return "", "", sent.err // the content failed, not ps5upload
		}
		return "", "", err
	}
	defer res.Body.Close()
	var out struct {
		ID   string `json:"upload_id"`
		Path string `json:"path"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&out); err != nil {
		return "", "", err
	}
	if out.ID == "" || out.Path == "" {
		return "", "", errors.New("ps5upload did not keep the file")
	}
	return out.ID, out.Path, nil
}

// remember keeps the error a reader ended with.
type remember struct {
	io.Reader
	err error
}

func (r *remember) Read(b []byte) (int, error) {
	n, err := r.Reader.Read(b)
	if err != nil && err != io.EOF {
		r.err = err
	}
	return n, err
}

// Discard removes an uploaded file.
func (c *Client) Discard(ctx context.Context, id string) error {
	ctx, cancel := context.WithTimeout(ctx, patience)
	defer cancel()
	return c.do(ctx, http.MethodDelete, "/api/files/upload/"+url.PathEscape(id), nil, nil, nil)
}

// Restore puts an uploaded backup in the place of a save.
func (c *Client) Restore(ctx context.Context, console string, save entry, path string) error {
	return c.do(ctx, http.MethodPost, "/api/save-backup/restore-file", nil, map[string]any{
		"addr": console, "title_id": save.Title, "zip": path, "save_path": save.Path, "user_id": uint32(save.User), "from_user": uint32(save.User),
	}, nil)
}
