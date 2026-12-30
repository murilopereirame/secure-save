# Pull saves from another service

Some consoles can't send their own saves, but a service on your network can read them, as [ps5upload](https://github.com/phantomptr/ps5upload) does for the PS5. A *source* connects such a service, and appears on the Plugins page. Scheduling, encryption, upload, versions, errors and the web page are already there.

A source says what it has, and how to download it:

```go
package myservice

type Source struct{ store *store.Store }

func New(st *store.Store) backup.Source { return &Source{st} }

func (s *Source) Info() backup.Info {
	return backup.Info{ID: "myservice", Name: "My Service", Platform: "ps3"}
}

func (s *Source) Offers(ctx context.Context, now bool) ([]backup.Offer, error) {
	if s.store.Source("myservice")["url"] == "" {
		return nil, nil // not set up yet
	}
	// Ask the service for its list, then for each save:
	return []backup.Offer{{
		Save: backup.Save{Game: "BLES00001", Profile: "user1", File: "BLES00001_2026-01-31_201500.zip", Saved: savedAt},
		Open: func(ctx context.Context) (io.ReadCloser, error) { return s.download(ctx, "BLES00001") },
	}}, nil
}
```

Then:

1. Put it in `internal/sources/myservice`.
2. Add `myservice.New` to `available` in `main.go`.
3. Implement `Configurable`, so its address can be entered on the Plugins page. `s.store.SetSource("myservice", values)` keeps the settings.

Settings belong on the web page, not in environment variables. An address typed there should only be able to reach the home network, as `homeOnly` does for ps5upload.

## Good to know

- **Every version needs its own file name.** One that is already stored is not downloaded again, so put the time it was saved in the name.
- `Offers` runs every half minute. If asking is expensive, remember the answer for a while, but always ask again when `now` is true.
- When the console is simply turned off, return what you had and no error, unless `now` is true.
- `Open` must return an error if the save changed while it was read. Half an old and half a new save is no backup.

## Optional

The web page shows these by itself when a source implements them. They are described in [`internal/backup/source.go`](../internal/backup/source.go).

| Interface | What it adds |
| --- | --- |
| `Configurable` | Settings on the Plugins page, such as an address |
| `Finder` | A button that looks for the console on the network |
| `Profiled` | A choice of whose saves are backed up, for consoles with more than one user |
| `Restorer` | Putting a version back on the console. The save that is there now is stored first. |
| `Library` | Names and covers of games |

[`internal/sources/ps5upload`](../internal/sources/ps5upload) implements all of them.

## Names and covers from the internet

A *catalog* knows games by their id, for consoles that send no name or cover. It is only used when "Online titles and covers" is on, and what a console sends always wins. To add one, implement `Catalog` from [`internal/backup/catalog.go`](../internal/backup/catalog.go) in [`internal/lookup`](../internal/lookup) and add it to `catalogs` there. For a list on GitHub, one line and a function that reads the names are enough.
