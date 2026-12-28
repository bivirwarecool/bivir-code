package desktop

import (
	"embed"
	"io/fs"
	"os"
	"strings"
)

// The frontend is embedded into the executable so bivir.exe can be copied
// anywhere and still opens its full interface. For UI development set
// BIVIR_WEB_DIR to a folder containing index.html to load files from disk
// instead (the window has to be reopened after editing).
//
//go:embed assets
var embeddedAssets embed.FS

// iconICO is embedded separately so the native window keeps its icon even when
// BIVIR_WEB_DIR points at a development asset folder.
//
//go:embed assets/icon.ico
var iconICO []byte

var (
	styleFiles = []string{
		"css/app.css",
	}
	scriptFiles = []string{
		"js/themes.js",
		"js/i18n.js",
		"js/util.js",
		"js/markdown.js",
		"js/overlays.js",
		"js/settings.js",
		"js/browser.js",
		"js/shaders.js",
		"js/pets.js",
		"js/snow.js",
		"js/app.js",
	}
)

func assetFS() fs.FS {
	if dir := strings.TrimSpace(os.Getenv("BIVIR_WEB_DIR")); dir != "" {
		return os.DirFS(dir)
	}
	sub, err := fs.Sub(embeddedAssets, "assets")
	if err != nil {
		return embeddedAssets
	}
	return sub
}

func readAsset(name string) (string, error) {
	b, err := fs.ReadFile(assetFS(), name)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// RenderIndex builds the single HTML document loaded into the WebView. Styles
// and scripts are inlined so the page needs no local web server and no network.
func RenderIndex() (string, error) {
	index, err := readAsset("index.html")
	if err != nil {
		return "", err
	}
	var styles strings.Builder
	for _, name := range styleFiles {
		s, err := readAsset(name)
		if err != nil {
			return "", err
		}
		styles.WriteString("/* " + name + " */\n")
		styles.WriteString(s)
		styles.WriteString("\n")
	}
	var scripts strings.Builder
	for _, name := range scriptFiles {
		s, err := readAsset(name)
		if err != nil {
			return "", err
		}
		scripts.WriteString("/* " + name + " */\n")
		scripts.WriteString(s)
		scripts.WriteString("\n")
	}
	html := strings.Replace(index, "/*{{STYLES}}*/", styles.String(), 1)
	html = strings.Replace(html, "/*{{SCRIPTS}}*/", scripts.String(), 1)
	return html, nil
}
