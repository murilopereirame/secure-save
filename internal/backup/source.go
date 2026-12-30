package backup

import (
	"context"
	"io"
)

// Source is a service we pull saves from, for consoles that can't send their own.
//
// A new one goes in internal/sources and is added to the list in main.go. The API and the web page
// pick it up from there. See docs/sources.md.
type Source interface {
	Info() Info
	// Offers lists the saves the service has. It is called every half minute, so a source that is
	// expensive to ask should remember its answer for a while. When now is true the person is
	// waiting: ask again, and report a console that is turned off as an error.
	Offers(ctx context.Context, now bool) ([]Offer, error)
}

// Offer is a save that can be downloaded. Its Platform and Source are filled in for you.
//
// Offers already stored are skipped by file name, so every version needs a name of its own, such
// as one with its date in it.
type Offer struct {
	Save
	Size int64
	// Skip keeps a save out of the backup, such as one of a profile that was not chosen. It is only
	// stored when a restore is about to replace it, so offer it all the same.
	Skip bool
	Open func(ctx context.Context) (io.ReadCloser, error)
}

// Info describes a source.
type Info struct {
	ID       string `json:"id"` // never change it: stored versions carry it
	Name     string `json:"name"`
	Platform string `json:"platform"`
	Help     string `json:"help"` // what to do before setting it up
}

// Configurable is a Source with settings on the web page.
type Configurable interface {
	Settings(ctx context.Context) Settings
	// Configure checks and keeps new settings. Return Invalid for what the person can correct.
	Configure(ctx context.Context, values map[string]string) error
}

// Settings is how a source is set up now.
type Settings struct {
	Ready   bool    `json:"ready"`
	Summary string  `json:"summary"`
	Error   string  `json:"error,omitempty"`
	Fields  []Field `json:"fields"`
}

// Field is one setting.
type Field struct {
	Key         string `json:"key"`
	Label       string `json:"label"`
	Value       string `json:"value"`
	Placeholder string `json:"placeholder,omitempty"`
	Number      bool   `json:"number,omitempty"`
	Min         int    `json:"min,omitempty"`
	Max         int    `json:"max,omitempty"`
	Find        bool   `json:"find,omitempty"`     // Finder can fill it in
	Profiles    bool   `json:"profiles,omitempty"` // Profiled lists what to choose from: ids with commas, or empty for all
}

// Finder is a Configurable that can look for consoles on the network.
type Finder interface {
	// Find gets the values as typed so far, which may not be saved yet.
	Find(ctx context.Context, values map[string]string) ([]Found, error)
}

// Found is a console on the network. Value goes in the field marked Find.
type Found struct {
	Value string `json:"value"`
	Name  string `json:"name"`
}

// Profiled is a Configurable for consoles with more than one user.
type Profiled interface {
	// Profiles lists the users on the console. It gets the values as typed so far, which may not
	// be saved yet, or nil for the settings that are kept.
	Profiles(ctx context.Context, values map[string]string) ([]Profile, error)
}

// Profile is a user of a console. ID is the Profile of their saves.
type Profile struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Saves int    `json:"saves"`
}

// Restorer is a Source that can also put a version back on the console.
//
// The save that is there now is offered and stored first. Restore must refuse when it can't be
// sure of that, such as while the game is running.
type Restorer interface {
	Restore(ctx context.Context, v Version, content func(io.Writer) error) error
}

// Library is a Source that knows its games' names and pictures.
type Library interface {
	Names(ctx context.Context) (map[string]string, error)
	Cover(ctx context.Context, game string) ([]byte, error)
}

// Invalid is a setting the person has to correct.
type Invalid string

func (e Invalid) Error() string { return string(e) }
