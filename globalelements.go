package certhub

import (
	"context"
	"fmt"
	"net/http"

	"github.com/CertHubCode/certhub-go/api/records"
)

// GlobalElements reads product data and system context collections, each with its own form.
type GlobalElements struct{ t *transport }

// List is every Global Element, or those of one type ("product_data_collection",
// "system_context_collection"); all when elementType is "".
func (g *GlobalElements) List(ctx context.Context, elementType string) ([]*GlobalElement, error) {
	params := &records.ListGlobalElementsParams{}
	if elementType != "" {
		t := records.GlobalElementType(elementType)
		params.Type = &t
	}
	var out []*GlobalElement
	err := g.t.call(ctx, "records", func(s string) (*http.Request, error) {
		return records.NewListGlobalElementsRequest(s, params)
	}, &out)
	return out, err
}

// Get is one Global Element.
func (g *GlobalElements) Get(ctx context.Context, id string) (*GlobalElement, error) {
	var out GlobalElement
	err := g.t.call(ctx, "records", func(s string) (*http.Request, error) {
		return records.NewGetSingleGlobalElementRequest(s, id)
	}, &out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// Find is the Global Element called name (case- and whitespace-insensitive).
func (g *GlobalElements) Find(ctx context.Context, name, elementType string) (*GlobalElement, error) {
	all, err := g.List(ctx, elementType)
	if err != nil {
		return nil, err
	}
	var matches []*GlobalElement
	for _, e := range all {
		if normalize(e.Name) == normalize(name) {
			matches = append(matches, e)
		}
	}
	switch len(matches) {
	case 1:
		return matches[0], nil
	case 0:
		return nil, fmt.Errorf("%w: Global Element %q does not exist", ErrGlobalElementNotFound, name)
	default:
		return nil, fmt.Errorf("%w: Global Element %q is ambiguous", ErrGlobalElementNotFound, name)
	}
}

// Records are the element's entries; record.Values(element.Fields()) gives their fields by certhub-key.
func (g *GlobalElements) Records(ctx context.Context, elementID string) ([]*Record, error) {
	if elementID == "" {
		return nil, errNoID
	}
	return (&Records{t: g.t}).List(ctx, RecordFilter{GlobalElementID: elementID})
}
