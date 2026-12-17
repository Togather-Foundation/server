package handlers

import (
	"errors"
	"net/url"
)

// Remove the API-only parameter before handing the query to shared filter parsers.
func parseCollectionTotal(query url.Values) (bool, error) {
	values := query["include_total"]
	query.Del("include_total")
	if len(values) == 0 || (len(values) == 1 && values[0] == "false") {
		return false, nil
	}
	if len(values) == 1 && values[0] == "true" {
		return true, nil
	}
	return false, errors.New("include_total must be true or false")
}
