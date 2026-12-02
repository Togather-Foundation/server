package api

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync"

	"gopkg.in/yaml.v3"
	jsonyaml "sigs.k8s.io/yaml"
)

const openAPISourcePath = "docs/api/openapi.yaml"

// maxParentTraversal is the maximum number of parent directories to traverse
// when searching for go.mod to determine the repository root. This prevents
// infinite loops in case the filesystem structure is unusual (e.g., symlinks,
// containers) while still allowing reasonable project nesting depth.
const maxParentTraversal = 10

const (
	openAPIJSONPath = "/api/v1/openapi.json"
	openAPIYAMLPath = "/api/v1/openapi.yaml"
	openAPIJSONType = "application/json"
	openAPIYAMLType = "application/x-yaml"
)

// openAPIHandlers caches the rendered document per router, so both formats
// describe the same node without using request headers to identify it.
func openAPIHandlers(baseURL string) (jsonHandler, yamlHandler http.HandlerFunc) {
	load := sync.OnceValues(func() (map[string][]byte, error) {
		return loadOpenAPI(baseURL)
	})

	serve := func(contentType string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet {
				w.Header().Set("Allow", "GET")
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}

			spec, err := load()
			if err != nil {
				http.Error(w, "openapi unavailable", http.StatusInternalServerError)
				return
			}

			w.Header().Set("Content-Type", contentType)
			_, _ = w.Write(spec[contentType])
		}
	}

	return serve(openAPIJSONType), serve(openAPIYAMLType)
}

func loadOpenAPI(baseURL string) (map[string][]byte, error) {
	data, err := os.ReadFile(openAPISourcePath)
	if err != nil {
		data, err = os.ReadFile(resolveOpenAPIPath())
		if err != nil {
			return nil, fmt.Errorf("read OpenAPI source: %w", err)
		}
	}

	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("parse OpenAPI source: %w", err)
	}
	if len(doc.Content) != 1 {
		return nil, errors.New("OpenAPI source must contain a document")
	}
	servers := yamlMappingValue(doc.Content[0], "servers")
	if servers == nil || servers.Kind != yaml.SequenceNode || len(servers.Content) != 1 {
		return nil, errors.New("OpenAPI source must declare one server")
	}
	serverURL := yamlMappingValue(servers.Content[0], "url")
	if serverURL == nil || serverURL.Kind != yaml.ScalarNode {
		return nil, errors.New("OpenAPI server must declare a URL")
	}

	// An unconfigured router can use the source document's relative target.
	if baseURL != "" {
		serverURL.Value = baseURL
	}
	yamlData, err := yaml.Marshal(&doc)
	if err != nil {
		return nil, fmt.Errorf("render OpenAPI YAML: %w", err)
	}
	jsonData, err := jsonyaml.YAMLToJSON(yamlData)
	if err != nil {
		return nil, fmt.Errorf("render OpenAPI JSON: %w", err)
	}
	return map[string][]byte{
		openAPIJSONType: jsonData,
		openAPIYAMLType: yamlData,
	}, nil
}

func yamlMappingValue(node *yaml.Node, key string) *yaml.Node {
	if node.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			return node.Content[i+1]
		}
	}
	return nil
}

func resolveOpenAPIPath() string {
	root, err := repoRoot()
	if err != nil {
		return openAPISourcePath
	}
	return filepath.Join(root, openAPISourcePath)
}

func repoRoot() (string, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for i := 0; i < maxParentTraversal; i++ {
		if _, err := os.Stat(filepath.Join(cwd, "go.mod")); err == nil {
			return cwd, nil
		}
		parent := filepath.Dir(cwd)
		if parent == cwd {
			break
		}
		cwd = parent
	}
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		return "", os.ErrNotExist
	}
	base := filepath.Dir(file)
	return filepath.Join(base, "..", ".."), nil
}
