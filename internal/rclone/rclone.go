// Package rclone talks to rclone's control API.
package rclone

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"
)

// Client is rclone running with `rclone rcd`.
type Client struct {
	URL, User, Pass string
	HTTP            *http.Client
}

// Call runs one API method.
func (c *Client) Call(ctx context.Context, method string, in, out any) error {
	if in == nil {
		in = struct{}{}
	}
	b, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(c.URL, "/")+"/"+method, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.SetBasicAuth(c.User, c.Pass)
	res, err := c.HTTP.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		slog.Warn("rclone is not answering", "error", err)
		return errors.New("rclone is not answering")
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 32<<20))
	if err != nil {
		return err
	}
	if res.StatusCode != http.StatusOK {
		var e struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(body, &e) != nil || e.Error == "" {
			e.Error = res.Status
		}
		return fmt.Errorf("rclone: %s", e.Error)
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(body, out)
}

// Example is a suggested value of an option.
type Example struct {
	Value    string `json:"Value"`
	Help     string `json:"Help"`
	Provider string `json:"Provider,omitempty"`
}

// Option is one setting a provider takes, or a question it asks while being set up.
type Option struct {
	Name       string    `json:"Name"`
	Help       string    `json:"Help"`
	Provider   string    `json:"Provider,omitempty"`
	Default    any       `json:"Default"`
	DefaultStr string    `json:"DefaultStr"`
	Examples   []Example `json:"Examples,omitempty"`
	Required   bool      `json:"Required"`
	IsPassword bool      `json:"IsPassword"`
	Sensitive  bool      `json:"Sensitive"`
	Exclusive  bool      `json:"Exclusive"`
	Advanced   bool      `json:"Advanced"`
	Type       string    `json:"Type"`
	Hide       int       `json:"Hide"`
	Exec       bool      `json:"Exec,omitempty"`
	IsPath     bool      `json:"IsPath,omitempty"`
}

// Provider is a kind of storage.
type Provider struct {
	Name        string   `json:"Name"`
	Prefix      string   `json:"Prefix"`
	Description string   `json:"Description"`
	Options     []Option `json:"Options"`
}

// Not storage of their own: they wrap another remote, or point into rclone's own container.
var hiddenProviders = []string{
	"alias", "archive", "cache", "chunker", "combine", "compress", "crypt", "hasher", "http", "local", "memory", "tardigrade", "union",
}

// unsafeOption reports whether an option runs a program or reads a file inside the rclone
// container. Those are never offered or accepted: a stolen session must not become a shell there.
func unsafeOption(o Option) bool {
	return o.Exec || o.IsPath || o.Name == "ssh" || strings.Contains(o.Name, "command") || strings.HasSuffix(o.Name, "_file")
}

// Providers lists the storage rclone supports, with the settings each takes.
func (c *Client) Providers(ctx context.Context) ([]Provider, error) {
	var out struct {
		Providers []Provider `json:"providers"`
	}
	if err := c.Call(ctx, "config/providers", nil, &out); err != nil {
		return nil, err
	}
	var list []Provider
	for _, p := range out.Providers {
		if slices.Contains(hiddenProviders, p.Prefix) {
			continue
		}
		p.Options = slices.DeleteFunc(p.Options, func(o Option) bool { return o.Hide != 0 || unsafeOption(o) })
		list = append(list, p)
	}
	return list, nil
}

// Question is what a provider still wants to know. State goes back with the answer.
type Question struct {
	State  string  `json:"state"`
	Option *Option `json:"option"`
	Error  string  `json:"error,omitempty"`
}

type step struct {
	State  string  `json:"State"`
	Option *Option `json:"Option"`
	Error  string  `json:"Error"`
}

// Create starts setting a remote up. A nil Question means it is ready.
func (c *Client) Create(ctx context.Context, name, kind string, params map[string]string) (*Question, error) {
	providers, err := c.Providers(ctx)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(providers, func(p Provider) bool { return p.Prefix == kind })
	if i < 0 {
		return nil, errors.New("that kind of storage can't be used")
	}
	clean := map[string]string{}
	for k, v := range params {
		if !slices.ContainsFunc(providers[i].Options, func(o Option) bool { return o.Name == k }) {
			return nil, fmt.Errorf("%s has no setting called %q", providers[i].Name, k)
		}
		if v != "" {
			clean[k] = v
		}
	}
	var s step
	err = c.Call(ctx, "config/create", map[string]any{
		"name": name, "type": kind, "parameters": clean,
		"opt": map[string]any{"nonInteractive": true, "obscure": true},
	}, &s)
	if err != nil {
		return nil, err
	}
	return c.settle(ctx, name, s)
}

// Answer continues setting a remote up.
func (c *Client) Answer(ctx context.Context, name, state, result string) (*Question, error) {
	s, err := c.answer(ctx, name, state, result)
	if err != nil {
		return nil, err
	}
	return c.settle(ctx, name, s)
}

func (c *Client) answer(ctx context.Context, name, state, result string) (step, error) {
	var s step
	err := c.Call(ctx, "config/update", map[string]any{
		"name": name, "parameters": map[string]string{},
		"opt": map[string]any{"nonInteractive": true, "continue": true, "state": state, "result": result},
	}, &s)
	return s, err
}

// settle answers the questions that have only one right answer here: rclone has no browser of its
// own, and the advanced settings were already offered.
func (c *Client) settle(ctx context.Context, name string, s step) (*Question, error) {
	for range 20 {
		if s.State == "" {
			if s.Error != "" {
				return nil, fmt.Errorf("rclone: %s", s.Error)
			}
			return nil, nil
		}
		reply := ""
		if s.Option != nil {
			switch s.Option.Name {
			case "config_is_local", "config_fs_advanced":
				reply = "false"
			default:
				return &Question{State: s.State, Option: s.Option, Error: s.Error}, nil
			}
		}
		var err error
		if s, err = c.answer(ctx, name, s.State, reply); err != nil {
			return nil, err
		}
	}
	return nil, errors.New("rclone kept asking the same question")
}

// Delete forgets a remote's settings. The files on it stay.
func (c *Client) Delete(ctx context.Context, name string) error {
	return c.Call(ctx, "config/delete", map[string]string{"name": name}, nil)
}

// Remotes lists the remotes rclone knows.
func (c *Client) Remotes(ctx context.Context) ([]string, error) {
	var out struct {
		Remotes []string `json:"remotes"`
	}
	err := c.Call(ctx, "config/listremotes", nil, &out)
	return out.Remotes, err
}

// Mkdir makes a folder, which also proves the login works.
func (c *Client) Mkdir(ctx context.Context, fs string) error {
	return c.Call(ctx, "operations/mkdir", map[string]string{"fs": fs, "remote": ""}, nil)
}

// List names what is directly in a folder.
func (c *Client) List(ctx context.Context, fs string) ([]string, error) {
	var out struct {
		List []struct {
			Name string `json:"Name"`
		} `json:"list"`
	}
	err := c.Call(ctx, "operations/list", map[string]string{"fs": fs, "remote": ""}, &out)
	var names []string
	for _, f := range out.List {
		names = append(names, f.Name)
	}
	return names, err
}

// Serve makes rclone offer fs to restic on addr, unless it already does.
func (c *Client) Serve(ctx context.Context, fs, addr, user, pass string) error {
	var list struct {
		List []struct {
			ID     string         `json:"id"`
			Params map[string]any `json:"params"`
		} `json:"list"`
	}
	if err := c.Call(ctx, "serve/list", nil, &list); err != nil {
		return err
	}
	for _, s := range list.List {
		if s.Params["addr"] != addr {
			continue
		}
		if s.Params["fs"] == fs && s.Params["user"] == user && s.Params["pass"] == pass {
			return nil
		}
		if err := c.Call(ctx, "serve/stop", map[string]string{"id": s.ID}, nil); err != nil {
			return err
		}
	}
	return c.Call(ctx, "serve/start", map[string]any{"type": "restic", "fs": fs, "addr": addr, "user": user, "pass": pass}, nil)
}

// Copy copies src to dst, reporting how far it is, and checks that every file arrived.
func (c *Client) Copy(ctx context.Context, src, dst string, progress func(fraction float64)) error {
	args := map[string]any{"srcFs": src, "dstFs": dst}
	if err := c.job(ctx, "sync/copy", args, progress); err != nil {
		return err
	}
	return c.job(ctx, "operations/check", map[string]any{"srcFs": src, "dstFs": dst, "oneWay": true}, func(float64) {})
}

func (c *Client) job(ctx context.Context, method string, args map[string]any, progress func(float64)) error {
	args["_async"] = true
	var started struct {
		ID int64 `json:"jobid"`
	}
	if err := c.Call(ctx, method, args, &started); err != nil {
		return err
	}
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	misses := 0
	for {
		select {
		case <-ctx.Done():
			stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			_ = c.Call(stop, "job/stop", map[string]any{"jobid": started.ID}, nil)
			return ctx.Err()
		case <-tick.C:
		}
		var st struct {
			Finished bool   `json:"finished"`
			Success  bool   `json:"success"`
			Error    string `json:"error"`
			Output   struct {
				Success *bool  `json:"success"`
				Status  string `json:"status"`
			} `json:"output"`
		}
		if err := c.Call(ctx, "job/status", map[string]any{"jobid": started.ID}, &st); err != nil {
			if misses++; misses > 5 {
				return err
			}
			continue
		}
		misses = 0
		if st.Finished {
			if !st.Success {
				return fmt.Errorf("rclone: %s", st.Error)
			}
			if st.Output.Success != nil && !*st.Output.Success {
				return fmt.Errorf("the copy does not match the original: %s", st.Output.Status)
			}
			return nil
		}
		var stats struct {
			Bytes int64 `json:"bytes"`
			Total int64 `json:"totalBytes"`
		}
		group := map[string]any{"group": fmt.Sprintf("job/%d", started.ID)}
		if c.Call(ctx, "core/stats", group, &stats) == nil && stats.Total > 0 {
			progress(min(float64(stats.Bytes)/float64(stats.Total), 1))
		}
	}
}
