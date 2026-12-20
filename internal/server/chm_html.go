package server

import (
	"bytes"
	"net/url"
	"path"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/charset"
)

func chmDecode(data []byte) string {
	sample := data[:min(len(data), 32768)]
	enc, name, certain := charset.DetermineEncoding(sample, "")
	if !certain {
		// HTML defaults to Windows-1252 without a declaration. Chinese CHMs
		// often omit it, and some compilations keep an outdated meta tag.
		if utf8.Valid(data) && !bytes.Contains(sample, []byte{0}) {
			return string(data)
		}
		if name == "windows-1252" || name == "utf-8" {
			detected, _ := detectTXT(sample, "", len(sample) < len(data))
			enc = txtEncodings[detected]
		}
	}
	text, _ := enc.NewDecoder().Bytes(data)
	return strings.TrimPrefix(string(text), "\ufeff")
}

func chmPath(name string) string {
	return strings.ToLower(path.Clean("/" + strings.ReplaceAll(name, "\\", "/")))
}

func chmLink(base, raw string) (string, string) {
	raw = strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	if _, local, ok := strings.Cut(raw, "::/"); ok {
		raw = "/" + local
	}
	u, err := url.Parse(raw)
	if err != nil || u.IsAbs() || u.Host != "" || strings.HasPrefix(raw, "//") {
		return "", ""
	}
	target := u.Path
	if target == "" {
		target = base
	} else if !strings.HasPrefix(target, "/") {
		target = path.Join(path.Dir(base), target)
	}
	if !utf8.ValidString(target) {
		target = chmDecode([]byte(target))
	}
	return chmPath(target), u.Fragment
}

func chmAttr(t html.Token, key string) string {
	for _, attr := range t.Attr {
		if attr.Key == key {
			return attr.Val
		}
	}
	return ""
}

func buildCHMIndex(pages, images []chmEntry, toc *chmEntry, data []byte) *chmIndex {
	idx := &chmIndex{pages: map[string]int{}, images: images, resources: map[string]int{}}
	for i, image := range images {
		idx.resources[chmPath(image.name)] = i
	}
	remaining := make(map[string]chmEntry, len(pages))
	for _, page := range pages {
		remaining[chmPath(page.name)] = page
	}
	add := func(key, title string) {
		entry, ok := remaining[key]
		if !ok {
			return
		}
		delete(remaining, key)
		if title == "" {
			title = path.Base(entry.name)
		}
		idx.pages[key] = len(idx.chapters)
		idx.chapters = append(idx.chapters, entry)
		idx.titles = append(idx.titles, title)
	}
	if toc != nil && len(data) > 0 {
		z := html.NewTokenizer(strings.NewReader(chmDecode(data)))
		var title, local string
		for kind := z.Next(); kind != html.ErrorToken; kind = z.Next() {
			if kind != html.StartTagToken && kind != html.SelfClosingTagToken {
				continue
			}
			t := z.Token()
			switch t.Data {
			case "object":
				title, local = "", ""
			case "param":
				value := strings.TrimSpace(chmAttr(t, "value"))
				switch strings.ToLower(chmAttr(t, "name")) {
				case "name":
					title = value
				case "local":
					local = value
				}
				if local != "" && title != "" {
					key, _ := chmLink(toc.name, local)
					if _, ok := remaining[key]; !ok {
						key, _ = chmLink("/", local)
					}
					add(key, title)
					title, local = "", ""
				}
			}
		}
	}
	// Keep pages omitted from the sitemap reachable via internal links.
	for _, page := range pages {
		add(chmPath(page.name), "")
	}
	if toc != nil && len(data) > 0 {
		idx.outline = chmOutline(toc.name, data, idx.pages)
	}
	return idx
}

type chmSection struct {
	Title    string        `json:"title"`
	Index    *int          `json:"index,omitempty"`
	Fragment string        `json:"fragment,omitempty"`
	Children []*chmSection `json:"children,omitempty"`
}

// Retain the sitemap hierarchy independently of the existing flat chapter
// index. More than one entry can target the same HTML file at different anchors.
func chmOutline(toc string, data []byte, pages map[string]int) []*chmSection {
	doc, err := html.Parse(strings.NewReader(chmDecode(data)))
	if err != nil {
		return nil
	}
	var outline []*chmSection
	count := 0
	var walk func(*html.Node, *[]*chmSection, **chmSection, int)
	walk = func(n *html.Node, list *[]*chmSection, last **chmSection, depth int) {
		if count >= 5000 || depth > 24 {
			return
		}
		if n.Type == html.ElementNode {
			switch n.Data {
			case "object":
				item := &chmSection{}
				var local string
				for el := n.FirstChild; el != nil; el = el.NextSibling {
					if el.Type != html.ElementNode || el.Data != "param" {
						continue
					}
					t := html.Token{Attr: el.Attr}
					switch strings.ToLower(chmAttr(t, "name")) {
					case "name":
						item.Title = strings.TrimSpace(chmAttr(t, "value"))
					case "local":
						local = strings.TrimSpace(chmAttr(t, "value"))
					}
				}
				if item.Title == "" {
					*last = nil
					return
				}
				if r := []rune(item.Title); len(r) > 256 {
					item.Title = string(r[:256])
				}
				if local != "" {
					key, frag := chmLink(toc, local)
					index, found := pages[key]
					if !found {
						key, frag = chmLink("/", local)
						index, found = pages[key]
					}
					if found {
						item.Index = &index
						if len(frag) <= 256 {
							item.Fragment = frag
						}
					}
				}
				*list = append(*list, item)
				*last = item
				count++
				return
			case "ul", "ol":
				if *last != nil {
					list = &(*last).Children
				}
				var child *chmSection
				last = &child
			}
		}
		for child := n.FirstChild; child != nil && count < 5000; child = child.NextSibling {
			walk(child, list, last, depth+1)
		}
	}
	var last *chmSection
	walk(doc, &outline, &last, 0)
	return outline
}

func (idx *chmIndex) render(base string, data []byte, resourceURL string) (string, error) {
	z := html.NewTokenizer(strings.NewReader(chmDecode(data)))
	var out strings.Builder
	var skip string
	for kind := z.Next(); kind != html.ErrorToken; kind = z.Next() {
		if out.Len() > 8<<20 {
			return "", errCHMLimit
		}
		t := z.Token()
		if skip != "" {
			if kind == html.EndTagToken && t.Data == skip {
				skip = ""
			}
			continue
		}
		switch kind {
		case html.TextToken:
			out.WriteString(html.EscapeString(t.Data))
			continue
		case html.StartTagToken, html.SelfClosingTagToken, html.EndTagToken:
		default:
			continue
		}
		switch t.Data {
		case "title", "script", "style", "iframe", "object", "svg", "template":
			if kind == html.StartTagToken {
				skip = t.Data
			}
			continue
		case "h1", "h2", "h3", "h4", "h5", "h6", "p", "br", "hr", "div", "span", "section", "article", "main", "blockquote", "pre", "code", "kbd", "samp", "strong", "b", "i", "em", "u", "s", "small", "sub", "sup", "ul", "ol", "li", "dl", "dt", "dd", "table", "thead", "tbody", "tfoot", "tr", "td", "th", "caption", "a", "img", "figure", "figcaption", "details", "summary":
		default:
			continue
		}
		if kind == html.EndTagToken {
			out.WriteString("</" + t.Data + ">")
			continue
		}
		// Rebuild attributes from scratch. Only server-generated links and
		// raster image URLs can reach the browser.
		safe := html.Token{Type: html.StartTagToken, Data: t.Data}
		attr := func(key, value string) { safe.Attr = append(safe.Attr, html.Attribute{Key: key, Val: value}) }
		anchor := chmAttr(t, "id")
		if anchor == "" && t.Data == "a" {
			anchor = chmAttr(t, "name")
		}
		if anchor != "" {
			attr("data-anchor", anchor)
		}
		switch t.Data {
		case "a":
			if href := chmAttr(t, "href"); href != "" {
				key, fragment := chmLink(base, href)
				if n, ok := idx.pages[key]; ok {
					attr("href", "#")
					attr("data-chapter", strconv.Itoa(n))
					if fragment != "" {
						attr("data-fragment", fragment)
					}
				}
			}
		case "img":
			key, _ := chmLink(base, chmAttr(t, "src"))
			n, ok := idx.resources[key]
			if !ok {
				continue
			}
			attr("loading", "lazy")
			attr("src", resourceURL+strconv.Itoa(n))
			attr("alt", chmAttr(t, "alt"))
		case "td", "th":
			for _, key := range []string{"rowspan", "colspan"} {
				if n, err := strconv.Atoi(chmAttr(t, key)); err == nil && n > 1 && n <= 100 {
					attr(key, strconv.Itoa(n))
				}
			}
		}
		out.WriteString(safe.String())
	}
	return out.String(), nil
}
