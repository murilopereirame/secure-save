package ps5upload

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"

	"github.com/murilopereirame/secure-save/internal/backup"
)

func TestAddress(t *testing.T) {
	for typed, want := range map[string]string{
		"http://ps5upload:19113":      "http://ps5upload:19113",
		" 192.168.1.240:19113/ ":      "http://192.168.1.240:19113",
		"https://ps5upload.home/ps5/": "https://ps5upload.home/ps5",
		"":                            "",
		"ftp://ps5upload":             "",
		"http://me:secret@ps5upload":  "",
		"http://ps5upload/?a=b":       "",
		"http://":                     "",
	} {
		got, err := address(typed)
		if got != want || (err == nil) != (want != "") {
			t.Errorf("%q gave %q, %v", typed, got, err)
		}
	}
}

func TestOnlyHomeIsReached(t *testing.T) {
	for a, want := range map[string]bool{
		"192.168.1.240": true, "172.30.50.2": true, "100.100.1.1": true, "::ffff:10.0.0.1": true, "fd00::1": true,
		"127.0.0.1": false, "::1": false, "169.254.169.254": false, "1.1.1.1": false, "0.0.0.0": false,
	} {
		if atHome(netip.MustParseAddr(a)) != want {
			t.Errorf("%s: wanted %v", a, want)
		}
	}
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	var invalid backup.Invalid
	if err := (&Client{URL: srv.URL, HTTP: homeOnly()}).Alive(t.Context()); !errors.As(err, &invalid) {
		t.Fatalf("this machine itself was reached: %v", err)
	}
}
