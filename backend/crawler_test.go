package backend

import (
	"os"
	"testing"
)

func TestParseServerCardsHugoMarkup(t *testing.T) {
	// Minified markup of linuxgsm.com since the Hugo rebuild: unquoted
	// attributes, relative image paths, name in .card-title.
	page := `<ul><li data-search="7 days to die sdtdserver"><a class=server-card href=/servers/sdtdserver/><img class=card-image src=/images/servers/sdtdserver-header_hu_706f.webp width=460 height=215 alt loading=lazy> <span class=card-body><span class=card-title>7 Days to Die</span> <span class=card-meta><code>sdtdserver</code></span></span></a></li>` +
		`<li><a class=server-card href=/servers/gmodserver/><img class=card-image src=/images/servers/gmod.webp alt> <span class=card-body><span class=card-title>Garry&rsquo;s Mod</span> <span class=card-meta><code>gmodserver</code></span></span></a></li>` +
		`<li><a href=/servers/ aria-current=page>Game Servers</a></li></ul>`

	cards := parseServerCards(page, linuxGSMServersURL)
	want := []serverCard{
		{Cmd: "sdtdserver", Name: "7 Days to Die", ImageURL: "https://linuxgsm.com/images/servers/sdtdserver-header_hu_706f.webp"},
		{Cmd: "gmodserver", Name: "Garry’s Mod", ImageURL: "https://linuxgsm.com/images/servers/gmod.webp"},
	}
	if len(cards) != len(want) {
		t.Fatalf("got %d cards, want %d: %+v", len(cards), len(want), cards)
	}
	for i := range want {
		if cards[i] != want[i] {
			t.Errorf("card %d = %+v, want %+v", i, cards[i], want[i])
		}
	}
}

func TestParseServerCardsQuotedMarkup(t *testing.T) {
	// The older WordPress layout: quoted absolute links, name as link text,
	// the same server linked twice (image card and text link).
	page := `<a href="https://linuxgsm.com/servers/vhserver/"><img src="https://linuxgsm.com/wp-content/vh.png"></a>` +
		`<a href="https://linuxgsm.com/servers/vhserver/">Valheim</a>` +
		`<a href='/servers/rustserver/'>Rust</a>`

	cards := parseServerCards(page, linuxGSMServersURL)
	want := []serverCard{
		{Cmd: "vhserver", Name: "Valheim", ImageURL: "https://linuxgsm.com/wp-content/vh.png"},
		{Cmd: "rustserver", Name: "Rust"},
	}
	if len(cards) != len(want) {
		t.Fatalf("got %d cards, want %d: %+v", len(cards), len(want), cards)
	}
	for i := range want {
		if cards[i] != want[i] {
			t.Errorf("card %d = %+v, want %+v", i, cards[i], want[i])
		}
	}
}

func TestIconExt(t *testing.T) {
	cases := map[string]string{
		"https://linuxgsm.com/a.webp":         ".webp",
		"https://linuxgsm.com/a.JPG":          ".jpg",
		"https://linuxgsm.com/a.jpeg?v=1":     ".jpg",
		"https://linuxgsm.com/a.png":          ".png",
		"https://linuxgsm.com/webp/a.png?x=1": ".png",
	}
	for in, want := range cases {
		if got := iconExt(in); got != want {
			t.Errorf("iconExt(%q) = %q, want %q", in, got, want)
		}
	}
}

// Set LGSM_SERVERS_HTML to a saved copy of https://linuxgsm.com/servers/
// to check the parser against the live page.
func TestParseServerCardsSavedPage(t *testing.T) {
	path := os.Getenv("LGSM_SERVERS_HTML")
	if path == "" {
		t.Skip("LGSM_SERVERS_HTML not set")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	cards := parseServerCards(string(data), linuxGSMServersURL)
	if len(cards) < 100 {
		t.Fatalf("only %d cards parsed", len(cards))
	}
	for _, c := range cards {
		if c.Name == "" || c.ImageURL == "" {
			t.Errorf("incomplete card %+v", c)
		}
	}
	t.Logf("%d cards, first %+v, last %+v", len(cards), cards[0], cards[len(cards)-1])
}
