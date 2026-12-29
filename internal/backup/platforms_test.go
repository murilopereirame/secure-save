package backup

import "testing"

func TestParsePlatform(t *testing.T) {
	for typed, want := range map[string]Platform{
		"Steam Deck":      {"steam-deck", "Steam Deck"},
		"  Steam   Deck ": {"steam-deck", "Steam Deck"},
		"steam-deck":      {"steam-deck", "steam-deck"},
		"Neo Geo (AES)":   {"neo-geo-aes", "Neo Geo (AES)"},
		"xbox 360":        {"xbox360", "Xbox 360"},
		"xbox360":         {"xbox360", "Xbox 360"},
		"ps vita":         {"vita", "PS Vita"},
	} {
		got, err := ParsePlatform(typed)
		if err != nil || got != want {
			t.Errorf("%q: %v %v, wanted %v", typed, got, err, want)
		}
		if !ValidPlatform(got.ID) {
			t.Errorf("%q gives an id that is not valid: %q", typed, got.ID)
		}
	}
	for _, typed := range []string{"", "  ", "--", "任天堂", "a\x00b", "12345678901234567890123456789012345678901"} {
		if got, err := ParsePlatform(typed); err == nil {
			t.Errorf("%q was accepted as %v", typed, got)
		}
	}
}

func TestPlatformName(t *testing.T) {
	names := map[string]string{"steam-deck": "Steam Deck"}
	for id, want := range map[string]string{"steam-deck": "Steam Deck", "ps2": "PS2", "older-one": "older-one"} {
		if got := PlatformName(names, id); got != want {
			t.Errorf("%s: %q, wanted %q", id, got, want)
		}
	}
}
