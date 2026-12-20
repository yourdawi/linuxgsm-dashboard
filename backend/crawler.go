package backend

import (
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

type GameCrawlItem struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Cmd  string `json:"cmd"`
	Icon string `json:"icon"`
	// SteamLogin marks games LinuxGSM can only install with a Steam account.
	SteamLogin bool `json:"steam_login,omitempty"`
}

type GameCrawler struct {
	mu        sync.Mutex
	status    string // idle | syncing
	progress  string
	lastError string
	games     []GameCrawlItem
	cachePath string
	iconsDir  string
}

func NewGameCrawler(configDir string) *GameCrawler {
	cachePath := filepath.Join(configDir, "games_cache.json")
	iconsDir := filepath.Join(configDir, "icons")

	crawler := &GameCrawler{
		status:    "idle",
		cachePath: cachePath,
		iconsDir:  iconsDir,
	}

	// Load cached games on startup if file exists
	crawler.LoadCache()
	return crawler
}

func (gc *GameCrawler) LoadCache() {
	gc.mu.Lock()
	defer gc.mu.Unlock()

	file, err := os.Open(gc.cachePath)
	if err != nil {
		return
	}
	defer file.Close()

	var games []GameCrawlItem
	if err := json.NewDecoder(file).Decode(&games); err == nil {
		gc.games = games
	}
}

func (gc *GameCrawler) GetStatus() (string, string, string) {
	gc.mu.Lock()
	defer gc.mu.Unlock()
	return gc.status, gc.progress, gc.lastError
}

var popularFallbackGames = []GameCrawlItem{
	{ID: "ark", Name: "Ark: Survival Evolved", Cmd: "arkserver", Icon: "/api/games/icon/arkserver"},
	{ID: "valheim", Name: "Valheim", Cmd: "vhserver", Icon: "/api/games/icon/vhserver"},
	{ID: "cs2", Name: "Counter-Strike 2", Cmd: "cs2server", Icon: "/api/games/icon/cs2server"},
	{ID: "rust", Name: "Rust", Cmd: "rustserver", Icon: "/api/games/icon/rustserver"},
	{ID: "minecraft", Name: "Minecraft", Cmd: "mcserver", Icon: "/api/games/icon/mcserver"},
	{ID: "sdtd", Name: "7 Days to Die", Cmd: "sdtdserver", Icon: "/api/games/icon/sdtdserver"},
	{ID: "gmod", Name: "Garry's Mod", Cmd: "gmodserver", Icon: "/api/games/icon/gmodserver"},
	{ID: "terraria", Name: "Terraria", Cmd: "tserver", Icon: "/api/games/icon/tserver"},
	{ID: "factorio", Name: "Factorio", Cmd: "fctrserver", Icon: "/api/games/icon/fctrserver"},
	{ID: "palworld", Name: "Palworld", Cmd: "pwserver", Icon: "/api/games/icon/pwserver"},
	{ID: "projectzomboid", Name: "Project Zomboid", Cmd: "pzserver", Icon: "/api/games/icon/pzserver"},
}

func (gc *GameCrawler) GetGames() []GameCrawlItem {
	gc.mu.Lock()
	defer gc.mu.Unlock()
	src := gc.games
	if len(src) == 0 {
		src = popularFallbackGames
	}
	games := make([]GameCrawlItem, len(src))
	for i, g := range src {
		g.SteamLogin = NeedsSteamLogin(g.Cmd)
		games[i] = g
	}
	return games
}

func (gc *GameCrawler) StartSync() {
	gc.mu.Lock()
	if gc.status == "syncing" {
		gc.mu.Unlock()
		return
	}
	gc.status = "syncing"
	gc.progress = "Starting fetch..."
	gc.lastError = ""
	gc.mu.Unlock()

	go gc.runSync()
}

func (gc *GameCrawler) runSync() {
	defer func() {
		gc.mu.Lock()
		gc.status = "idle"
		gc.mu.Unlock()
	}()

	// Create icons directory if missing
	os.MkdirAll(gc.iconsDir, 0755)

	// 1. Fetch the server list page
	resp, err := crawlerHTTPClient.Get(linuxGSMServersURL)
	if err != nil {
		gc.mu.Lock()
		gc.lastError = "Failed to fetch LinuxGSM page: " + err.Error()
		gc.mu.Unlock()
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		gc.mu.Lock()
		gc.lastError = fmt.Sprintf("Failed to fetch LinuxGSM page: HTTP %d", resp.StatusCode)
		gc.mu.Unlock()
		return
	}

	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, 10<<20))
	if err != nil {
		gc.mu.Lock()
		gc.lastError = "Failed to read response body: " + err.Error()
		gc.mu.Unlock()
		return
	}

	cards := parseServerCards(string(bodyBytes), linuxGSMServersURL)
	if len(cards) == 0 {
		gc.mu.Lock()
		gc.lastError = "No gameserver cards found in HTML. Check page selector."
		gc.mu.Unlock()
		return
	}

	gc.mu.Lock()
	gc.progress = fmt.Sprintf("Found %d game servers, caching icons...", len(cards))
	gc.mu.Unlock()

	crawledGames := make([]GameCrawlItem, 0, len(cards))
	for i, card := range cards {
		iconPath := ""
		if card.ImageURL != "" {
			destPath := filepath.Join(gc.iconsDir, card.Cmd+iconExt(card.ImageURL))
			if _, statErr := os.Stat(destPath); statErr != nil {
				gc.downloadFile(card.ImageURL, destPath)
			}
			iconPath = "/api/games/icon/" + card.Cmd
		}

		crawledGames = append(crawledGames, GameCrawlItem{
			ID:   strings.TrimSuffix(card.Cmd, "server"),
			Name: card.Name,
			Cmd:  card.Cmd,
			Icon: iconPath,
		})

		gc.mu.Lock()
		gc.progress = fmt.Sprintf("Processing games (%d of %d)...", i+1, len(cards))
		gc.mu.Unlock()
	}

	// 3. Save cache
	cacheFile, err := os.Create(gc.cachePath)
	if err == nil {
		json.NewEncoder(cacheFile).Encode(crawledGames)
		cacheFile.Close()
	}

	gc.mu.Lock()
	gc.games = crawledGames
	gc.progress = fmt.Sprintf("Successfully synced %d servers!", len(crawledGames))
	gc.mu.Unlock()
}

func (gc *GameCrawler) downloadFile(url string, destPath string) error {
	// Icons are fetched from the public LinuxGSM site only via HTTPS and with a size cap.
	if !strings.HasPrefix(url, "https://") {
		return fmt.Errorf("refusing non-https icon url")
	}
	resp, err := crawlerHTTPClient.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected status %d", resp.StatusCode)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return err
	}
	return os.WriteFile(destPath, data, 0644)
}

// crawlerHTTPClient bounds every request made by the crawler.
var crawlerHTTPClient = &http.Client{Timeout: 30 * time.Second}

const linuxGSMServersURL = "https://linuxgsm.com/servers/"

// serverCard is one game server found on the LinuxGSM server list page.
type serverCard struct {
	Cmd      string
	Name     string
	ImageURL string // absolute URL, empty if the card has no image
}

var (
	anchorRegex    = regexp.MustCompile(`(?is)<a\b([^>]*)>(.*?)</a>`)
	imgRegex       = regexp.MustCompile(`(?is)<img\b([^>]*)>`)
	cardTitleRegex = regexp.MustCompile(`(?is)<[a-z0-9]+\b[^>]*\bclass\s*=\s*["']?[^"'>]*\bcard-title\b[^>]*>(.*?)</`)
	codeRegex      = regexp.MustCompile(`(?is)<code\b[^>]*>.*?</code>`)
	tagRegex       = regexp.MustCompile(`<[^>]*>`)
	serverPathRe   = regexp.MustCompile(`/servers/([a-z0-9\-]+server)/?(?:[?#].*)?$`)
)

// attrValue reads an HTML attribute from the inside of a tag. It accepts
// double-quoted, single-quoted and unquoted values, since minified pages
// (the current Hugo build of linuxgsm.com) drop the quotes.
func attrValue(attrs, name string) string {
	re := regexp.MustCompile(`(?is)(?:^|\s)` + regexp.QuoteMeta(name) + `\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'>]+))`)
	m := re.FindStringSubmatch(attrs)
	if m == nil {
		return ""
	}
	for _, v := range m[1:] {
		if v != "" {
			return html.UnescapeString(v)
		}
	}
	return ""
}

// parseServerCards extracts the game servers from the server list HTML.
// Links are matched by their /servers/<cmd>server/ target, so the parser
// does not depend on class names; those only refine the name.
func parseServerCards(page, baseURL string) []serverCard {
	base, _ := url.Parse(baseURL)
	var cards []serverCard
	seen := make(map[string]int)

	for _, m := range anchorRegex.FindAllStringSubmatch(page, -1) {
		href := attrValue(m[1], "href")
		pm := serverPathRe.FindStringSubmatch(href)
		if pm == nil {
			continue
		}
		cmd := pm[1]
		inner := m[2]

		imgURL := ""
		if im := imgRegex.FindStringSubmatch(inner); im != nil {
			if src := attrValue(im[1], "src"); src != "" {
				if ref, err := url.Parse(src); err == nil && base != nil {
					imgURL = base.ResolveReference(ref).String()
				}
			}
		}

		name := ""
		if tm := cardTitleRegex.FindStringSubmatch(inner); tm != nil {
			name = cleanText(tm[1])
		}
		if name == "" {
			// No title element: use the link text without the script name.
			name = cleanText(codeRegex.ReplaceAllString(inner, " "))
		}

		if idx, ok := seen[cmd]; ok {
			if cards[idx].ImageURL == "" {
				cards[idx].ImageURL = imgURL
			}
			if len(name) > len(cards[idx].Name) {
				cards[idx].Name = name
			}
			continue
		}
		seen[cmd] = len(cards)
		cards = append(cards, serverCard{Cmd: cmd, Name: name, ImageURL: imgURL})
	}

	for i := range cards {
		if len(cards[i].Name) < 2 {
			n := strings.TrimSuffix(cards[i].Cmd, "server")
			cards[i].Name = strings.ToUpper(n[:1]) + n[1:]
		}
	}
	return cards
}

func cleanText(s string) string {
	s = tagRegex.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	return strings.Join(strings.Fields(s), " ")
}

func iconExt(imgURL string) string {
	p := strings.ToLower(imgURL)
	if u, err := url.Parse(imgURL); err == nil {
		p = strings.ToLower(u.Path)
	}
	switch {
	case strings.HasSuffix(p, ".jpg"), strings.HasSuffix(p, ".jpeg"):
		return ".jpg"
	case strings.HasSuffix(p, ".webp"):
		return ".webp"
	}
	return ".png"
}
