package web

import (
	_ "embed"
	"mime"
	"net/http"
	"strconv"
	"strings"
)

//go:embed index.html
var indexHTML []byte

//go:embed index.md
var indexMarkdown []byte

//go:embed not-found.html
var notFoundHTML []byte

//go:embed not-found.md
var notFoundMarkdown []byte

// IndexHandler serves the landing page at the web root.
func IndexHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Cache-Control", "public, max-age=3600, must-revalidate")
		advertiseMarkdown(w, "/index.md")
		writeNegotiatedPage(w, r, http.StatusOK, indexHTML, indexMarkdown)
	})
}

// IndexMarkdownHandler serves the canonical Markdown representation of the landing page.
func IndexMarkdownHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Cache-Control", "public, max-age=3600, must-revalidate")
		writePage(w, r, http.StatusOK, "text/markdown", indexMarkdown)
	})
}

// NotFoundHandler serves guidance for an unmatched web path.
func NotFoundHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeNegotiatedPage(w, r, http.StatusNotFound, notFoundHTML, notFoundMarkdown)
	})
}

func advertiseMarkdown(w http.ResponseWriter, path string) {
	w.Header().Add("Link", "<"+path+`>; rel="alternate"; type="text/markdown"`)
}

func writeNegotiatedPage(w http.ResponseWriter, r *http.Request, status int, html, markdown []byte) {
	w.Header().Add("Vary", "Accept")
	if prefersMarkdown(r) {
		writePage(w, r, status, "text/markdown", markdown)
		return
	}
	writePage(w, r, status, "text/html", html)
}

func writePage(w http.ResponseWriter, r *http.Request, status int, mediaType string, body []byte) {
	w.Header().Set("Content-Type", mediaType+"; charset=utf-8")
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
}

// Wildcard ranges leave the default as HTML. Markdown is opt-in via an
// explicit type with nonzero quality and no higher-priority explicit HTML.
func prefersMarkdown(r *http.Request) bool {
	var markdownQ, htmlQ float64
	for _, value := range r.Header.Values("Accept") {
		for entry := range strings.SplitSeq(value, ",") {
			mediaType, params, err := mime.ParseMediaType(entry)
			if err != nil {
				continue
			}
			q := 1.0
			if quality, ok := params["q"]; ok {
				q, err = strconv.ParseFloat(quality, 64)
				if err != nil || !(q >= 0 && q <= 1) {
					continue
				}
			}
			switch mediaType {
			case "text/markdown":
				markdownQ = max(markdownQ, q)
			case "text/html":
				htmlQ = max(htmlQ, q)
			}
		}
	}
	return markdownQ > 0 && markdownQ >= htmlQ
}
