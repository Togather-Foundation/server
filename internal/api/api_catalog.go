package api

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
)

const (
	apiCatalogPath = "/.well-known/api-catalog"
	apiCatalogType = `application/linkset+json; profile="https://www.rfc-editor.org/info/rfc9727"`
)

func registerAPIDiscovery(mux *http.ServeMux, baseURL string) {
	node := strings.TrimRight(baseURL, "/")
	openAPIJSON, openAPIYAML := openAPIHandlers(node)
	mux.Handle(openAPIJSONPath, openAPIJSON)
	mux.Handle(openAPIYAMLPath, openAPIYAML)
	mux.Handle(apiCatalogPath, apiCatalogHandler(node))
}

type catalogLink struct {
	Href string `json:"href"`
	Type string `json:"type,omitempty"`
}

type catalogLinkSet struct {
	Anchor      string        `json:"anchor"`
	Item        []catalogLink `json:"item,omitempty"`
	ServiceDesc []catalogLink `json:"service-desc,omitempty"`
	ServiceDoc  []catalogLink `json:"service-doc,omitempty"`
}

func apiCatalogHandler(node string) http.HandlerFunc {
	url := node + apiCatalogPath
	entry := node + "/api/v1/events"
	catalog := struct {
		Linkset []catalogLinkSet `json:"linkset"`
	}{
		Linkset: []catalogLinkSet{
			{
				Anchor: url,
				Item:   []catalogLink{{Href: entry}},
			},
			{
				Anchor: entry,
				ServiceDesc: []catalogLink{
					{Href: node + openAPIJSONPath, Type: openAPIJSONType},
					{Href: node + openAPIYAMLPath, Type: openAPIYAMLType},
				},
				ServiceDoc: []catalogLink{{Href: node + "/api/docs", Type: "text/html"}},
			},
		},
	}
	data, err := json.Marshal(catalog)
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if err != nil {
			http.Error(w, "API catalog unavailable", http.StatusInternalServerError)
			return
		}

		w.Header().Set("Link", "<"+url+">; rel=\"api-catalog\"")
		w.Header().Set("Content-Type", apiCatalogType)
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodGet {
			_, _ = w.Write(data)
		}
	}
}
