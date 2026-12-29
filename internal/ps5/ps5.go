// Package ps5 talks to ps5upload, which does all the work with the console itself.
package ps5

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// Client is a ps5upload engine.
type Client struct {
	URL  string
	HTTP *http.Client
}

// ErrOffline is returned when ps5upload itself does not answer.
var ErrOffline = errors.New("ps5upload is not answering")

func (c *Client) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.URL, "/")+path, body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return ErrOffline
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 16<<20))
	if err != nil {
		return err
	}
	if res.StatusCode/100 != 2 {
		var e struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(b, &e) != nil || e.Error == "" {
			e.Error = res.Status
		}
		return fmt.Errorf("ps5upload: %s", e.Error)
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(b, out)
}

// Backups is ps5upload's automatic save backup.
type Backups struct {
	Settings struct {
		Enabled  bool     `json:"enabled"`
		Dir      string   `json:"dir"`
		Hosts    []string `json:"hosts"`
		Interval int      `json:"interval_minutes"`
	} `json:"settings"`
	Status struct {
		Running   bool   `json:"running"`
		LastAt    int64  `json:"last_at"`
		Failed    int    `json:"failed"`
		LastError string `json:"last_error"`
	} `json:"status"`
}

// Backups reads the automatic backup's settings and status.
func (c *Client) Backups(ctx context.Context) (b Backups, err error) {
	return b, c.do(ctx, http.MethodGet, "/api/save-backup", nil, &b)
}

// Enable turns automatic backups of console on, into dir as ps5upload sees it.
func (c *Client) Enable(ctx context.Context, console, dir string, interval int) error {
	return c.do(ctx, http.MethodPut, "/api/save-backup", map[string]any{
		"enabled": true, "dir": dir, "include_hosts": []string{console}, "interval_minutes": interval,
	}, nil)
}

// Skip leaves a console out of the automatic backups.
func (c *Client) Skip(ctx context.Context, console string) error {
	return c.do(ctx, http.MethodPut, "/api/save-backup", map[string]any{"remove_hosts": []string{console}}, nil)
}

// Collect asks for the changed saves now. It returns at once.
func (c *Client) Collect(ctx context.Context) error {
	return c.do(ctx, http.MethodPost, "/api/save-backup/run", nil, nil)
}

// Found is a console seen on the network.
type Found struct {
	IP     string `json:"ip"`
	Name   string `json:"hostname"`
	Likely bool   `json:"likely_ps5"`
	Ready  bool   `json:"payload_port_open"`
}

// Discover looks for consoles.
func (c *Client) Discover(ctx context.Context) ([]Found, error) {
	var out struct {
		Candidates []Found `json:"candidates"`
	}
	err := c.do(ctx, http.MethodPost, "/api/discover", map[string]any{"ask_consoles": true}, &out)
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
	if err := c.do(ctx, http.MethodGet, "/api/ps5/apps/installed?addr="+url.QueryEscape(console), nil, &out); err != nil {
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
	q := url.Values{"addr": {console}, "title_id": {title}, "size": {"384"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(c.URL, "/")+"/api/ps5/app-icon?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return nil, ErrOffline
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("no picture: %s", res.Status)
	}
	return io.ReadAll(io.LimitReader(res.Body, 8<<20))
}

// SavePath finds the folder on the console that holds a user's save of a game.
func (c *Client) SavePath(ctx context.Context, console, title string, user uint32) (string, error) {
	var out struct {
		Saves []struct {
			Title string `json:"title_id"`
			User  int64  `json:"user_id"`
			Path  string `json:"path"`
		} `json:"saves"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/ps5/saves/list?addr="+url.QueryEscape(console), nil, &out); err != nil {
		return "", err
	}
	for _, s := range out.Saves {
		if s.Title == title && uint32(s.User) == user {
			return s.Path, nil
		}
	}
	return "", errors.New("the PS5 has no save of this game for that user yet: start the game once and save, then try again")
}

// Restore puts a backup back on the console. ps5upload backs up the save it replaces first.
func (c *Client) Restore(ctx context.Context, console, title, zip, savePath string, user uint32) error {
	return c.do(ctx, http.MethodPost, "/api/save-backup/restore-file", map[string]any{
		"addr": console, "title_id": title, "zip": zip, "save_path": savePath, "user_id": user, "from_user": user,
	}, nil)
}

func parseUser(hex string) (uint32, error) {
	n, err := strconv.ParseUint(hex, 16, 32)
	return uint32(n), err
}
