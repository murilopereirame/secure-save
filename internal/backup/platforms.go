package backup

import (
	"errors"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const maxPlatform = 40

// Platform is a kind of console. ID goes in addresses, paths and tags; Name is for people.
type Platform struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Platforms with a usual spelling. Any other works too.
var knownPlatforms = []Platform{
	{"ps1", "PS1"}, {"ps2", "PS2"}, {"ps3", "PS3"}, {"ps4", "PS4"}, {"ps5", "PS5"}, {"psp", "PSP"}, {"vita", "PS Vita"},
	{"xbox", "Xbox"}, {"xbox360", "Xbox 360"}, {"switch", "Switch"}, {"wii", "Wii"}, {"wiiu", "Wii U"}, {"3ds", "3DS"}, {"gamecube", "GameCube"},
}

// slug turns a name into an id: "Steam Deck" becomes "steam-deck".
func slug(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		switch {
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			b.WriteRune(r)
		case b.Len() > 0 && !strings.HasSuffix(b.String(), "-"):
			b.WriteByte('-')
		}
	}
	return strings.TrimSuffix(b.String(), "-")
}

// ParsePlatform reads what someone typed for a console: a name or an id.
func ParsePlatform(typed string) (Platform, error) {
	name := strings.Join(strings.Fields(typed), " ")
	id := slug(name)
	if id == "" || utf8.RuneCountInString(name) > maxPlatform || strings.ContainsFunc(name, unicode.IsControl) {
		return Platform{}, errors.New("enter a console of at most 40 characters, with at least one letter from a to z or digit")
	}
	for _, p := range knownPlatforms {
		if id == p.ID || id == slug(p.Name) {
			return p, nil
		}
	}
	return Platform{id, name}, nil
}

// PlatformName is how to show a platform. names are the ones people typed, by id.
func PlatformName(names map[string]string, id string) string {
	if i := slices.IndexFunc(knownPlatforms, func(p Platform) bool { return p.ID == id }); i >= 0 {
		return knownPlatforms[i].Name
	}
	if n := names[id]; n != "" {
		return n
	}
	return id
}

// Platforms lists the known platforms and the ones people typed.
func Platforms(names map[string]string) []Platform {
	out := slices.Clone(knownPlatforms)
	for id, name := range names {
		out = append(out, Platform{id, name})
	}
	slices.SortFunc(out, func(a, b Platform) int {
		return strings.Compare(strings.ToLower(a.Name)+a.ID, strings.ToLower(b.Name)+b.ID)
	})
	return out
}
