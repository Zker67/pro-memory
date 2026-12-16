// Package projicon finds a project's own icon in its folder: what its app config or entry page declares,
// then the paths frameworks keep it at, then the apps of its workspace. It is the detection of Vibe Atlas
// (github.com/Zker67/vibe-atlas, icons*.go, MIT, same author), without its storage. Detection never runs
// a project's code, never follows a link out of its folder and never fetches a remote picture.
package projicon

import (
	"bytes"
	"encoding/xml"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Project icons come from local app declarations, then conventional paths.
// Workspace manifests locate nested apps; Unity GUID lookup is confined to
// Assets. Detection never executes a project's code or fetches remote images.

// iconStems are where projects keep their icon, in the order looked at.
var iconStems = []string{
	"favicon",
	"public/favicon",
	"app/favicon",
	"app/icon",
	"src/favicon",
	"src/app/icon",
	"assets/favicon",
	"assets/icon",
	"static/favicon",
	"logo",
	"public/logo",
	"public/icon",
	"src-tauri/icons/icon", // Tauri
	"resources/icon",       // MyGo, electron-vite
	"build/appicon",        // Wails
	"build/icon",           // electron-builder
	"app-icon",
	"app_icon",
	"assets/app-icon",
	"assets/app_icon",
	"public/app-icon",
	"public/app_icon",
	"resources/app-icon",
	"resources/app_icon",
	"icon",
}

// iconExts are the extensions tried after each stem, the bitmaps first as
// before SVG was taken. ICO is left out: Next and Vue CLI put the same one
// in every project.
var iconExts = []string{".png", ".webp", ".svg"}

// appleIconStems are where the icon for the home screen of iPhones is kept:
// the project's icon too, looked at last.
var appleIconStems = []string{
	"apple-touch-icon",
	"public/apple-touch-icon",
	"static/apple-touch-icon",
}

// templateIcons are the pictures the templates of frameworks put in every
// project, by name: an entry page that declares one says nothing of the
// project.
var templateIcons = map[string]bool{
	"vite.svg":       true,
	"react.svg":      true,
	"vue.svg":        true,
	"svelte.svg":     true,
	"next.svg":       true,
	"vercel.svg":     true,
	"nuxt.svg":       true,
	"tauri.svg":      true,
	"electron.svg":   true,
	"typescript.svg": true,
	"javascript.svg": true,
}

// iconSources are the entry pages whose declared icon is looked at next.
var iconSources = []string{
	"index.html",
	"public/index.html",
	"src/index.html",
	"app/routes/__root.tsx",
	"src/routes/__root.tsx",
	"app/root.tsx",
	"src/root.tsx",
}

// skippedIconDirs are the folders, right in a project's, never looked into
// for its icon: what tools download or build.
var skippedIconDirs = map[string]bool{
	"node_modules": true,
	"dist":         true,
	"build":        true,
	"out":          true,
	"target":       true,
	"vendor":       true,
	"coverage":     true,
	"library":      true,
	"temp":         true,
	"obj":          true,
	"logs":         true,
	"builds":       true,
}

// maxIconSourceBytes is the largest entry page read for its icon.
const maxIconSourceBytes = 256 << 10

// maxIconFileBytes is the largest picture taken as an icon.
const maxIconFileBytes = 4 << 20

// maxIconSVGBytes is the largest SVG taken as an icon: drawn in every row
// of the sidebar, a large one would slow it down.
const maxIconSVGBytes = 1 << 20

var (
	linkTag  = regexp.MustCompile(`(?is)<link\b[^>]*>`)
	iconRel  = regexp.MustCompile(`(?i)\brel\s*=\s*["'](?:shortcut\s+)?icon["']`)
	appleRel = regexp.MustCompile(`(?i)\brel\s*=\s*["']apple-touch-icon(?:-precomposed)?["']`)
	hrefAttr = regexp.MustCompile(`(?i)\bhref\s*=\s*["']([^"'?#]+)`)
	// A link of a route's head in JSX: { rel: "icon", href: "/x.png" }.
	braces    = regexp.MustCompile(`\{[^{}]*\}`)
	iconProp  = regexp.MustCompile(`(?i)\brel\s*:\s*["'](?:shortcut\s+)?icon["']`)
	appleProp = regexp.MustCompile(`(?i)\brel\s*:\s*["']apple-touch-icon(?:-precomposed)?["']`)
	hrefProp  = regexp.MustCompile(`(?i)\bhref\s*:\s*["']([^"'?#]+)`)
	scheme    = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]*:`)
)

// iconHref returns the address of the icon an entry page declares, or "".
func iconHref(source string) string {
	return declaredHref(source, iconRel, iconProp)
}

// appleIconHref returns the address of the icon for the home screen of
// iPhones an entry page declares, or "".
func appleIconHref(source string) string {
	return declaredHref(source, appleRel, appleProp)
}

// declaredHref returns the address of the first link of an entry page
// whose rel matches: an HTML link (rel), or an object of JSX (prop).
func declaredHref(source string, rel, prop *regexp.Regexp) string {
	for _, tag := range linkTag.FindAllString(source, -1) {
		if rel.MatchString(tag) {
			if m := hrefAttr.FindStringSubmatch(tag); m != nil {
				return m[1]
			}
		}
	}
	for _, obj := range braces.FindAllString(source, -1) {
		if prop.MatchString(obj) {
			if m := hrefProp.FindStringSubmatch(obj); m != nil {
				return m[1]
			}
		}
	}
	return ""
}

// iconHrefPaths returns the files, relative to the project's folder and
// with forward slashes, that href in the entry page at source may mean.
// Addresses of the web and those that climb out of the folder give none.
func iconHrefPaths(href, source string) []string {
	href = strings.TrimSpace(href)
	if href == "" || strings.HasPrefix(href, "//") || scheme.MatchString(href) {
		return nil
	}
	rooted := strings.HasPrefix(href, "/")
	var parts []string
	for _, p := range strings.Split(strings.ReplaceAll(href, `\`, "/"), "/") {
		switch p {
		case "", ".":
		case "..":
			return nil
		default:
			parts = append(parts, p)
		}
	}
	if len(parts) == 0 {
		return nil
	}
	clean := strings.Join(parts, "/")
	var out []string
	add := func(p string) {
		for _, q := range out {
			if q == p {
				return
			}
		}
		out = append(out, p)
	}
	if dir := path.Dir(source); !rooted && dir != "." {
		add(dir + "/" + clean)
	}
	add("public/" + clean)
	add(clean)
	return out
}

// isSVG tells whether data is an SVG picture: XML whose first element is
// svg.
func isSVG(data []byte) bool {
	d := xml.NewDecoder(bytes.NewReader(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))))
	d.Strict = false
	for {
		tok, err := d.Token()
		if err != nil {
			return false
		}
		if el, ok := tok.(xml.StartElement); ok {
			return el.Name.Local == "svg"
		}
	}
}

// readIconFile reads the picture at rel in folder: PNG or WebP by its
// content, or SVG by its content and name, not too large, not one templates put in every project. It
// returns nil for anything else.
func readIconFile(folder, rel string) []byte {
	if templateIcons[strings.ToLower(path.Base(rel))] {
		return nil
	}
	data := readIconInput(folder, rel, maxIconFileBytes)
	if data == nil {
		return nil
	}
	switch http.DetectContentType(data) {
	case "image/png", "image/webp":
		return data
	}
	// SVG only by its name too: a .png that holds markup is no icon.
	if strings.EqualFold(path.Ext(rel), ".svg") && len(data) <= maxIconSVGBytes && isSVG(data) {
		return data
	}
	return nil
}

// findProjectIcon returns the project's own icon in folder and where it
// is, relative to the folder with forward slashes; nil when there is none.
// The root comes first, then declared workspaces, then direct app folders.
func findProjectIcon(folder string) ([]byte, string) {
	if folder == "" {
		return nil, ""
	}
	// Avoid manifest traversal entirely when the root already has an icon.
	if data, rel := findIconIn(folder); data != nil {
		return data, rel
	}
	dirs := append(workspaceAppDirs(folder), appDirs(folder)...)
	seen := map[string]bool{}
	for _, dir := range dirs {
		if seen[dir] {
			continue
		}
		seen[dir] = true
		if data, rel := findIconIn(filepath.Join(folder, dir)); data != nil {
			if dir != "" {
				rel = dir + "/" + rel
			}
			return data, rel
		}
	}
	return nil, ""
}

// appDirs returns direct folders with an app marker, sorted by name.
func appDirs(folder string) []string {
	remaining := 4096
	entries := iconEntries(folder, ".", &remaining)
	slices.SortFunc(entries, func(a, b os.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	patterns := workspacePatterns(folder)
	var dirs []string
	for _, e := range entries {
		name := e.Name()
		if !e.IsDir() || skipIconDir(name) || len(dirs) >= maxIconAppDirs {
			continue
		}
		excluded := false
		for _, pattern := range patterns {
			if strings.HasPrefix(pattern, "!") && iconGlobMatch(iconRelativePath(pattern[1:]), name) {
				excluded = true
				break
			}
		}
		if !excluded && isIconAppDir(folder, name) {
			dirs = append(dirs, name)
		}
	}
	return dirs
}

// Explicit app and entry-page declarations outrank conventional filenames.
func findIconIn(folder string) ([]byte, string) {
	if data, rel := configuredIcon(folder); data != nil {
		return data, rel
	}
	if data, rel := declaredIcon(folder, iconHref); data != nil {
		return data, rel
	}
	if data, rel := firstIconFile(folder, iconStems, iconExts); data != nil {
		return data, rel
	}
	if data, rel := declaredIcon(folder, appleIconHref); data != nil {
		return data, rel
	}
	return firstIconFile(folder, appleIconStems, []string{".png"})
}

// firstIconFile returns the first icon at a stem with an extension.
func firstIconFile(folder string, stems, exts []string) ([]byte, string) {
	for _, stem := range stems {
		for _, ext := range exts {
			if data := readIconFile(folder, stem+ext); data != nil {
				return data, stem + ext
			}
		}
	}
	return nil, ""
}

// declaredIcon returns the first icon an entry page in folder declares, as
// href reads it.
func declaredIcon(folder string, href func(string) string) ([]byte, string) {
	for _, src := range iconSources {
		text := readIconInput(folder, src, maxIconSourceBytes)
		if text == nil {
			continue
		}
		for _, rel := range iconHrefPaths(href(string(text)), src) {
			if data := readIconFile(folder, rel); data != nil {
				return data, rel
			}
		}
	}
	return nil, ""
}
