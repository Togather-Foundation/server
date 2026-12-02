package web

import (
	"bytes"
	"embed"
	htmltemplate "html/template"
	"io"
	"net/http"
	"strings"
	texttemplate "text/template"
)

//go:embed api-docs/dist/*
var ApiDocsFS embed.FS

//go:embed api-docs/quickstart.html
var quickstartHTML string

//go:embed api-docs/quickstart.md
var quickstartMarkdown string

// APIDocsHandler serves the script-free quickstart and embedded Scalar reference.
// The examples use the configured node URL.
func APIDocsHandler(baseURL string) http.Handler {
	baseURL = strings.TrimRight(baseURL, "/")
	data := struct {
		ShellURL string
		MCPURL   string
	}{
		ShellURL: "'" + strings.ReplaceAll(baseURL, "'", "'\\''") + "'",
		MCPURL:   baseURL + "/mcp",
	}

	var html, markdown bytes.Buffer
	if err := htmltemplate.Must(htmltemplate.New("quickstart").Parse(quickstartHTML)).Execute(&html, data); err != nil {
		panic("render HTML quickstart: " + err.Error())
	}
	if err := texttemplate.Must(texttemplate.New("quickstart").Parse(quickstartMarkdown)).Execute(&markdown, data); err != nil {
		panic("render Markdown quickstart: " + err.Error())
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}

		switch r.URL.Path {
		case "/api/docs", "/api/docs/":
			w.Header().Set("Cache-Control", "no-cache, must-revalidate")
			advertiseMarkdown(w, "/api/docs.md")
			writeNegotiatedPage(w, r, http.StatusOK, html.Bytes(), markdown.Bytes())
		case "/api/docs.md":
			w.Header().Set("Cache-Control", "no-cache, must-revalidate")
			writePage(w, r, http.StatusOK, "text/markdown", markdown.Bytes())
		case "/api/docs/reference", "/api/docs/index.html":
			w.Header().Set("Cache-Control", "no-cache, must-revalidate")
			// Vue's runtime and the bundled HTML use eval and inline scripts.
			// Keep this policy scoped to the interactive reference.
			w.Header().Set("Content-Security-Policy",
				"default-src 'self'; "+
					"style-src 'self' 'unsafe-inline'; "+
					"script-src 'self' 'unsafe-inline' 'unsafe-eval'; "+
					"font-src 'self' https://fonts.scalar.com; "+
					"connect-src 'self' https://proxy.scalar.com https://api.scalar.com")
			serveAPIDocsAsset(w, r, "index.html")
		case "/api/docs/scalar-standalone.js":
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			serveAPIDocsAsset(w, r, "scalar-standalone.js")
		default:
			NotFoundHandler().ServeHTTP(w, r)
		}
	})
}

func serveAPIDocsAsset(w http.ResponseWriter, r *http.Request, name string) {
	file, err := ApiDocsFS.Open("api-docs/dist/" + name)
	if err != nil {
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	defer func() { _ = file.Close() }()

	stat, err := file.Stat()
	if err != nil {
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	http.ServeContent(w, r, name, stat.ModTime(), file.(io.ReadSeeker))
}
