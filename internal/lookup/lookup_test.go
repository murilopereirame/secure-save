package lookup

import (
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/murilopereirame/secure-save/internal/backup"
)

// internet answers with made-up files, by the end of their address.
type internet struct {
	files map[string]string
	asked []string
}

func (n *internet) RoundTrip(r *http.Request) (*http.Response, error) {
	at, _ := url.PathUnescape(r.URL.String())
	n.asked = append(n.asked, at)
	for end, body := range n.files {
		if strings.HasSuffix(at, end) {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
		}
	}
	return &http.Response{StatusCode: 404, Body: http.NoBody, Request: r}, nil
}

func (n *internet) find(t *testing.T, platform string, games ...string) (map[string]backup.Details, error) {
	t.Helper()
	for _, c := range catalogs(&http.Client{Transport: n}) {
		if slices.Contains(c.Platforms(), platform) {
			return c.Find(t.Context(), games)
		}
	}
	t.Fatalf("no catalog for %s", platform)
	return nil, nil
}

func TestNames(t *testing.T) {
	web := &internet{files: map[string]string{
		"redump/Sony - PlayStation 3.dat": "clrmamepro (\n\tname \"Sony\"\n)\ngame (\n\tname \"A Game (Europe) (En,Fr)\"\n\tserial \"BLES-01017, BLES-01018\"\n\trom ( name \"x\" serial \"BLES-09999\" )\n)\n",
		"PlayStation 3 (PSN).dat":         "game (\n\tname \"Hats (Europe) (DLC)\"\n\tserial \"NPEB-00001\"\n)\ngame (\n\tname \"Small Game (Europe)\"\n\tserial \"NPEB-00001\"\n)\n",
		"game-data.json":                  `{"PCSE00001": "Pocket Game"}`,
		"PlayStation Vita.dat":            "game (\n\tname \"Other Name (USA)\"\n\tserial \"PCSE-00001\"\n)\n",
		"PSP.data.json":                   `{"ULUS-10041": {"title": "On the Road (Demo)"}, "ULES-00151": {"title": ["The League", "La Ligue"]}}`,
		"GameIndex.yaml":                  "# list\nSLUS-20312:\n  name: \"Tenth \\\"Story\\\"\"\n  gsHWFixes:\n    name: \"no\"\nSLPS-25050:\n  name: \"十\"\n  name-en: \"Ten\"\n",
		"xboxgames.json":                  `[{"title": "First", "serial": "4d530004"}]`,
		"redump-xbox-info.json":           `{"MS00402A": {"Name": "Not this"}, "MS01202A": {"Name": "Disc Only"}, "x": {}}`,
		"x360db/main/games.json":          `[{"id": "4D5307E6", "alternative_id": ["4D5307FF"], "title": "Third"}]`,
	}}
	for _, c := range []struct{ platform, game, name string }{
		{"ps3", "BLES01017", "A Game"},
		{"ps3", "BLES01018-AUTOSAVE", "A Game"},
		{"ps3", "BLES09999", ""},
		{"ps3", "NPEB00001", "Small Game"},
		{"vita", "PCSE00001", "Pocket Game"},
		{"psp", "ULUS10041", "On the Road"},
		{"psp", "ULES00151", "The League"},
		{"ps2", "SLUS-20312", `Tenth "Story"`},
		{"ps2", "BASLUS-20312SAVE", `Tenth "Story"`},
		{"ps2", "SLUS_203.12", `Tenth "Story"`},
		{"ps2", "SLPS-25050", "Ten"},
		{"xbox", "4D530004", "First"},
		{"xbox", "0x4d53000c", "Disc Only"},
		{"xbox360", "4d5307e6", "Third"},
		{"xbox360", "4D5307FF", "Third"},
	} {
		got, err := web.find(t, c.platform, c.game)
		if err != nil || got[c.game].Name != c.name {
			t.Errorf("%s %s: %q %v, wanted %q", c.platform, c.game, got[c.game].Name, err, c.name)
		}
	}
	web.asked = nil
	if got, err := web.find(t, "ps2", "my-homebrew"); len(got) != 0 || err != nil || len(web.asked) != 0 {
		t.Errorf("asked %v about an id that is not a serial: %v %v", web.asked, got, err)
	}
	if _, err := web.find(t, "ps1", "SLUS-00594"); err == nil {
		t.Error("a list that is gone was not reported")
	}
}

func TestCover(t *testing.T) {
	web := &internet{files: map[string]string{"GameIndex.yaml": "", "/covers/default/SLUS-20312.jpg": "picture"}}
	got, err := web.find(t, "ps2", "SLUS20312", "SLUS-99999")
	if err != nil {
		t.Fatal(err)
	}
	if len(web.asked) != 1 {
		t.Errorf("covers were fetched before they were wanted: %v", web.asked)
	}
	if b, err := got["SLUS20312"].Cover(t.Context()); string(b) != "picture" || err != nil {
		t.Errorf("%q %v", b, err)
	}
	if b, err := got["SLUS-99999"].Cover(t.Context()); b != nil || err != nil {
		t.Errorf("a missing cover: %q %v", b, err)
	}
	web.files["SLUS-99999.jpg"] = strings.Repeat("x", maxCover+1)
	if _, err := got["SLUS-99999"].Cover(t.Context()); err == nil {
		t.Error("a huge cover was accepted")
	}
}

func TestPlayStation(t *testing.T) {
	store := `[
["Own and Another",{"name":"Own and Another","image":"https://image.api.playstation.com/pack.png","uuid":"UP1-PPSA00001_00-PACK"}],
["Own PS4 & PS5",{"name":"Own PS4 & PS5","image":"https://image.api.playstation.com/own.png?w=54","uuid":"UP1-PPSA00001_00-X"}],
["Own Gold",{"name":"Own Gold","image":"https://image.api.playstation.com/gold.png","uuid":"UP1-PPSA00001_00-GOLD"}],
["American Deluxe",{"name":"American Deluxe","image":"https://image.api.playstation.com/deluxe.png","uuid":"UP1-PPSA00002_00-D"}],
["American",{"name":"American","image":"https://image.api.playstation.com/us4.png","uuid":"UP1-CUSA00002_00-X"}],
["American",{"name":"American","image":"https://image.api.playstation.com/us5.png","uuid":"UP1-PPSA00002_00-X"}],
["Elsewhere",{"image":"https://example.com/x.png","uuid":"UP1-PPSA00004_00-X"}]
]`
	web := &internet{files: map[string]string{
		"All_Titles.tsv": "titleId\tconceptId\tname\tcontentId\n" +
			"PPSA00001_00\t1\tOwn\tUP1-PPSA00001_00-X\nCUSA00002_00\t2\tAmerican\t\nPPSA00002_00\t2\tAmerican\t\nPPSA00003_00\t2\tEuropean\t\n" +
			"PPSA00004_00\t0\tElsewhere\t\nPPSA00005_00\t0\tNo longer sold\tEP1-PPSA00005_00-X\n",
		"/titlecontainer/GB/en/999/PPSA00005_00/image?w=440&h=440": "british",
		"/titlecontainer/US/en/999/PPSA99999_00/image?w=440&h=440": "unlisted",
		"/psn/!.json":   store,
		"own.png?w=440": "own", "us4.png?w=440": "us4", "us5.png?w=440": "us5",
	}}
	check := func() {
		t.Helper()
		got, err := web.find(t, "ps5", "PPSA00001", "PPSA00003", "PPSA00004", "PPSA00005", "PPSA99999", "SAVEDATA")
		if err != nil {
			t.Fatal(err)
		}
		for id, want := range map[string][2]string{
			"PPSA00001": {"Own", "own"},
			"PPSA00003": {"European", "us5"}, // the same game, on the same console
			"PPSA00004": {"Elsewhere", ""},   // never from another site
			"PPSA00005": {"No longer sold", "british"},
			"PPSA99999": {"", "unlisted"},
			"SAVEDATA":  {"", ""},
		} {
			var cover []byte
			if d := got[id]; d.Cover != nil {
				cover, _ = d.Cover(t.Context())
			}
			if got[id].Name != want[0] || string(cover) != want[1] {
				t.Errorf("%s: %q %q, wanted %v", id, got[id].Name, cover, want)
			}
		}
	}
	check()
	// The name the author announced for this file.
	delete(web.files, "/psn/!.json")
	web.files["/psn/!.jsonl"] = store
	check()
	// Names still work without the pictures.
	delete(web.files, "/psn/!.jsonl")
	if got, err := web.find(t, "ps4", "CUSA00002"); err == nil || got["CUSA00002"].Name != "American" {
		t.Errorf("%v %v", got, err)
	}
}

func TestXboxPicture(t *testing.T) {
	for id, want := range map[string]string{
		"4D530004": github + "igiteam/xbox-covers/master/titles/MS/004/cover_front.jpg",
		"45410083": github + "igiteam/xbox-covers/master/titles/EA/131/cover_front.jpg",
		"2E2E0001": "", // "..", not a publisher
		"FFFF0001": "",
	} {
		if got := xboxPicture(id); got != want {
			t.Errorf("%s: %q, wanted %q", id, got, want)
		}
	}
}

func TestSwitch(t *testing.T) {
	web := &internet{files: map[string]string{
		"US.en.json": `{
"1": {"id": "0100000000010000", "name": "Odd Hat – Switch 2 Edition", "iconUrl": "https://img-eshop.cdn.nintendo.net/i/two.jpg", "category": ["x"]},
"2": {"id": "0100000000010000", "name": "Odd Hat", "iconUrl": "https://img-eshop.cdn.nintendo.net/i/one.jpg", "category": null},
"3": {"id": "0100000000010000", "name": "Odd Hat Bundle", "iconUrl": null},
"4": {"id": "0100000000020000", "name": null, "iconUrl": null},
"5": {"id": "0100000000030000", "name": "Elsewhere", "iconUrl": "https://example.com/x.jpg"}}`,
		"/i/one.jpg": "one",
	}}
	got, err := web.find(t, "switch", "0100000000010000", "0x0100000000020000", "0100000000030000", "homebrew")
	if err != nil || len(got) != 2 || got["0100000000010000"].Name != "Odd Hat" {
		t.Fatalf("%+v %v", got, err)
	}
	if b, err := got["0100000000010000"].Cover(t.Context()); string(b) != "one" || err != nil {
		t.Errorf("%q %v", b, err)
	}
	if d := got["0100000000030000"]; d.Name != "Elsewhere" || d.Cover != nil {
		t.Errorf("a picture from another site was accepted: %+v", d)
	}
	web.files["US.en.json"] = `{"1": {"id": "01`
	if _, err := web.find(t, "switch", "0100000000010000"); err == nil {
		t.Error("a list that was cut off was not reported")
	}
}

func TestRetro(t *testing.T) {
	web := &internet{files: map[string]string{
		"redump/Nintendo - GameCube.dat": `
game (
	name "Tale of Wind, The - Sea (Japan)"
	serial "DL-DOL-GTWJ-JPN"
)
game (
	name "Tale of Wind, The - Sea (USA) (Demo)"
	serial "DL-DOL-DTWE-USA"
)
game (
	name "Tale of Wind, The - Sea (USA) (Rev 1)"
	serial "DL-DOL-GTWE-USA"
)
game (
	name "Tale of Wind, The - Sea (USA)"
	serial "DL-DOL-GTWE-USA"
)
game (
	name "Cats & Dogs (Europe)"
	serial "DL-DOL-GCDP-EUR"
)
`,
		"no-intro/Nintendo - Super Nintendo Entertainment System.dat":                        "game (\n\tname \"Moon (USA)\"\n)\n",
		"Nintendo_-_GameCube/master/Named_Boxarts/Tale of Wind, The - Sea (USA).png":         "usa",
		"Nintendo_-_GameCube/master/Named_Boxarts/Cats _ Dogs (Europe).png":                  "Cats (Europe).png",
		"Nintendo_-_GameCube/master/Named_Boxarts/Cats (Europe).png":                         "linked",
		"Nintendo_-_Super_Nintendo_Entertainment_System/master/Named_Boxarts/Moon (USA).png": "moon",
	}}
	for _, c := range []struct{ platform, game, name, cover string }{
		{"gamecube", "GTWE01", "The Tale of Wind - Sea", "usa"},
		{"gamecube", "01-GTWE-save", "The Tale of Wind - Sea", "usa"},
		{"gamecube", "47545745", "The Tale of Wind - Sea", "usa"},
		{"gamecube", "GTWJ", "The Tale of Wind - Sea", "usa"}, // no Japanese art
		{"gamecube", "the_tale.of-wind_sea", "The Tale of Wind - Sea", "usa"},
		{"gamecube", "GCDP", "Cats & Dogs", "linked"},
		{"gamecube", "XXXX", "", ""},
		{"snes", "Moon.srm", "Moon", "moon"},
		{"snes", "Sun", "", ""},
	} {
		got, err := web.find(t, c.platform, c.game)
		if err != nil {
			t.Fatal(err)
		}
		var cover []byte
		if d := got[c.game]; d.Cover != nil {
			if cover, err = d.Cover(t.Context()); err != nil {
				t.Error(err)
			}
		}
		if got[c.game].Name != c.name || string(cover) != c.cover {
			t.Errorf("%s: %q %q, wanted %q %q", c.game, got[c.game].Name, cover, c.name, c.cover)
		}
	}
}

func TestSteam(t *testing.T) {
	web := &internet{files: map[string]string{
		"/steam/!.json": `[
["Bug Knight",{"name":"Bug Knight","image":"https://shared.akamai.steamstatic.com/a/header.jpg?t=1","uuid":"900"}],
["Bug Knight",{"name":"Bug Knight","image":"https://shared.akamai.steamstatic.com/b/header.jpg","uuid":"300"}],
["300",{"name":"300","image":"https://example.com/x.jpg","uuid":"7"}]
]`,
		"/apps/300/library_600x900.jpg": "tall",
		"/a/header.jpg?t=1":             "wide",
	}}
	got, err := web.find(t, "pc", "300", "900", "bug-knight", "other")
	if err != nil || len(got) != 3 {
		t.Fatalf("%+v %v", got, err)
	}
	for game, cover := range map[string]string{"300": "tall", "bug-knight": "tall", "900": "wide"} {
		if b, err := got[game].Cover(t.Context()); got[game].Name != "Bug Knight" || string(b) != cover || err != nil {
			t.Errorf("%s: %q %q %v", game, got[game].Name, b, err)
		}
	}
}
