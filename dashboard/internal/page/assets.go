package page

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"html/template"
	"strings"
)

//go:embed assets
var assets embed.FS

//go:embed templates
var templates embed.FS

// brand names a directory under assets/brand. The build sets it with -ldflags.
// When it is empty, the pages show the product name and no mark.
var brand string

// Asset is one file that the pages load.
type Asset struct {
	// ContentType is the media type of Body.
	ContentType string
	// Body is the file. It must not be changed.
	Body []byte
}

type brandFiles struct {
	Name    string
	Mark    template.HTML
	Favicon bool
}

var (
	static      = staticFiles(brand)
	currentMark = brandOf(brand)
	// staticVersion changes when the style or the script changes, so a browser never mixes two releases.
	staticVersion = versionOf(static)
)

// StaticFile returns the file that the pages load as /static/name.
func StaticFile(name string) (Asset, bool) {
	file, ok := static[name]
	return file, ok
}

func staticFiles(brand string) map[string]Asset {
	dark := string(mustRead("assets/dark.css"))
	rules := ":root[data-theme=\"dark\"] {\n" + dark + "}\n" +
		"@media (prefers-color-scheme: dark) {\n:root:not([data-theme]) {\n" + dark + "}\n}\n"
	style := strings.Replace(string(mustRead("assets/style.css")), "/*DARK*/\n", rules, 1)
	files := map[string]Asset{
		"style.css":                {ContentType: "text/css; charset=utf-8", Body: []byte(style)},
		"app.js":                   {ContentType: "text/javascript; charset=utf-8", Body: mustRead("assets/app.js")},
		"Geist-Variable.woff2":     {ContentType: "font/woff2", Body: mustRead("assets/fonts/Geist-Variable.woff2")},
		"GeistMono-Variable.woff2": {ContentType: "font/woff2", Body: mustRead("assets/fonts/GeistMono-Variable.woff2")},
		"OFL.txt":                  {ContentType: "text/plain; charset=utf-8", Body: mustRead("assets/fonts/OFL.txt")},
	}
	if brand != "" {
		if icon, err := assets.ReadFile("assets/brand/" + brand + "/favicon.svg"); err == nil {
			files["favicon.svg"] = Asset{ContentType: "image/svg+xml", Body: icon}
		}
	}
	return files
}

// brandOf reads the mark and the name of a brand. An unknown brand has neither.
func brandOf(brand string) brandFiles {
	if brand == "" {
		return brandFiles{}
	}
	dir := "assets/brand/" + brand + "/"
	name, nameErr := assets.ReadFile(dir + "name.txt")
	mark, markErr := assets.ReadFile(dir + "mark.svg")
	_, iconErr := assets.ReadFile(dir + "favicon.svg")
	if nameErr != nil || markErr != nil {
		return brandFiles{}
	}
	return brandFiles{
		Name:    strings.TrimSpace(string(name)),
		Mark:    template.HTML(mark), // #nosec G203 -- the mark is a file of this program
		Favicon: iconErr == nil,
	}
}

func versionOf(files map[string]Asset) string {
	sum := sha256.New()
	_, _ = sum.Write(files["style.css"].Body)
	_, _ = sum.Write(files["app.js"].Body)
	return hex.EncodeToString(sum.Sum(nil))[:12]
}

// mustRead reads an embedded file. A missing file is a fault of the build, and every test fails.
func mustRead(name string) []byte {
	body, err := assets.ReadFile(name)
	if err != nil {
		panic(err)
	}
	return body
}
