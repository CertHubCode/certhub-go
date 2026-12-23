package certhub

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/CertHubCode/certhub-go/api/techdoc"
)

// Products reads products (Tech Doc).
type Products struct{ t *transport }

// List is the latest revision of every product the key's user can see. With slim, the
// knowledge units and topics are left out: much faster for a product picker.
func (p *Products) List(ctx context.Context, slim bool) ([]*Product, error) {
	build := techdoc.NewListProductsRequest
	if slim {
		build = techdoc.NewListLatestProductsRevisionsForAllProductsSlimRequest
	}
	var body struct {
		Products []*Product `json:"products"`
	}
	if err := p.t.call(ctx, "techdoc", build, &body); err != nil {
		return nil, err
	}
	if slim {
		// The slim list carries knowledge units as bare {"_id"} references; a Product's
		// KnowledgeUnits are full units, so they are left out.
		for _, product := range body.Products {
			product.KnowledgeUnits = nil
		}
	}
	return body.Products, nil
}

// ProductOptions pick the product revision.
type ProductOptions struct {
	// Version pins the product version ("1.2"); the latest when empty.
	Version string
	// LatestApproved takes the latest approved version instead of the latest.
	LatestApproved bool
	// IncludeFamilies also returns the knowledge units the product shares through its product families.
	IncludeFamilies bool
}

// Get is one product by its history ID (the ID in the dashboard URL).
func (p *Products) Get(ctx context.Context, productHistoryID string, opts *ProductOptions) (*Product, error) {
	if opts == nil {
		opts = &ProductOptions{}
	}
	params := &techdoc.GetProductParams{
		Version:                          optString(opts.Version),
		LatestApproved:                   optTrue(opts.LatestApproved),
		CombineRelatedProductFamiliesKus: optTrue(opts.IncludeFamilies),
	}
	var out Product
	err := p.t.call(ctx, "techdoc", func(s string) (*http.Request, error) {
		return techdoc.NewGetProductRequest(s, productHistoryID, params)
	}, &out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// KnowledgeUnits reads knowledge units (Tech Doc).
type KnowledgeUnits struct{ t *transport }

// Get is a KU revision by its history ID: the latest one, or version "1.2". The returned
// ID is the revision ID a record's knowledge_unit_id needs.
func (k *KnowledgeUnits) Get(ctx context.Context, knowledgeUnitHistoryID, version string, latestApproved bool) (*KnowledgeUnit, error) {
	params := &techdoc.GetKnowledgeUnitParams{Version: optString(version), LatestApproved: optTrue(latestApproved)}
	var out KnowledgeUnit
	err := k.t.call(ctx, "techdoc", func(s string) (*http.Request, error) {
		return techdoc.NewGetKnowledgeUnitRequest(s, knowledgeUnitHistoryID, params)
	}, &out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// KnowledgeTopics reads knowledge topics (Tech Doc).
type KnowledgeTopics struct{ t *transport }

// ListOptions filter KnowledgeTopics.List. Filter by something: an unfiltered list is slow on large tenants.
type TopicFilter struct {
	ProductHistoryID string
	// KnowledgeUnitHistoryID and KnowledgeUnitVersion go together: the topics of one KU revision.
	KnowledgeUnitHistoryID string
	KnowledgeUnitVersion   string
}

// List is the topics of a product (history ID), or of one KU revision.
func (k *KnowledgeTopics) List(ctx context.Context, filter TopicFilter) ([]*KnowledgeTopic, error) {
	if (filter.KnowledgeUnitHistoryID == "") != (filter.KnowledgeUnitVersion == "") {
		return nil, fmt.Errorf("certhub: KnowledgeUnitHistoryID and KnowledgeUnitVersion go together")
	}
	params := &techdoc.ListKnowledgeTopicsParams{
		ProductHistoryID:       optString(filter.ProductHistoryID),
		KnowledgeUnitHistoryID: optString(filter.KnowledgeUnitHistoryID),
		KnowledgeUnitVersion:   optString(filter.KnowledgeUnitVersion),
	}
	var out []*KnowledgeTopic
	err := k.t.call(ctx, "techdoc", func(s string) (*http.Request, error) {
		return techdoc.NewListKnowledgeTopicsRequest(s, params)
	}, &out)
	return out, err
}

// Get is a KT by its revision ID, with its form schema (Fields). With
// includeUseCaseConfig it also loads the use-case relations (Relations), which costs the
// server a product-wide query; only ask for it when you need it.
func (k *KnowledgeTopics) Get(ctx context.Context, knowledgeTopicID string, includeUseCaseConfig bool) (*KnowledgeTopic, error) {
	params := &techdoc.GetKnowledgeTopicParams{IncludeUseCaseConfig: optTrue(includeUseCaseConfig)}
	var out KnowledgeTopic
	err := k.t.call(ctx, "techdoc", func(s string) (*http.Request, error) {
		return techdoc.NewGetKnowledgeTopicRequest(s, knowledgeTopicID, params)
	}, &out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// Resolve is a topic of the product at one product version, by name or history ID.
//
// History IDs are stable; revision IDs change with every approved version, so store
// history IDs in configuration and resolve them here at run time.
func (k *KnowledgeTopics) Resolve(ctx context.Context, productHistoryID, topic string, opts *ProductOptions) (*KnowledgeTopic, error) {
	product, err := (&Products{t: k.t}).Get(ctx, productHistoryID, opts)
	if err != nil {
		return nil, err
	}
	selected, err := selectTopics(product, []string{topic})
	if err != nil {
		return nil, err
	}
	return selected[0], nil
}

// Versions is every version of each topic (by any of its revision ids), in one call, keyed
// by the id asked for; an id the tenant does not have is left out. At most 500 ids per call.
func (k *KnowledgeTopics) Versions(ctx context.Context, knowledgeTopicIDs ...string) (map[string][]TopicVersion, error) {
	if len(knowledgeTopicIDs) == 0 {
		return map[string][]TopicVersion{}, nil
	}
	var body struct {
		Items []struct {
			KnowledgeTopicID string         `json:"knowledge_topic_id"`
			Versions         []TopicVersion `json:"versions"`
		} `json:"items"`
	}
	err := k.t.call(ctx, "techdoc", func(s string) (*http.Request, error) {
		r, err := jsonBody(map[string]any{"knowledge_topic_ids": knowledgeTopicIDs})
		if err != nil {
			return nil, err
		}
		return techdoc.NewGetKtVersionsBatchRequestWithBody(s, "application/json", r)
	}, &body)
	if err != nil {
		return nil, err
	}
	out := make(map[string][]TopicVersion, len(body.Items))
	for _, item := range body.Items {
		out[item.KnowledgeTopicID] = item.Versions
	}
	return out, nil
}

// Find is the product's topic called name (case- and whitespace-insensitive).
func (k *KnowledgeTopics) Find(ctx context.Context, productHistoryID, name string) (*KnowledgeTopic, error) {
	topics, err := k.List(ctx, TopicFilter{ProductHistoryID: productHistoryID})
	if err != nil {
		return nil, err
	}
	var matches, own []*KnowledgeTopic
	for _, kt := range topics {
		if normalize(kt.Name) == normalize(name) {
			matches = append(matches, kt)
			// /kt/?product_history_id= also returns the product families' topics; prefer the product's own.
			if kt.ProductHistoryID == productHistoryID {
				own = append(own, kt)
			}
		}
	}
	if len(own) > 0 {
		return own[0], nil
	}
	if len(matches) > 0 {
		return matches[0], nil
	}
	return nil, fmt.Errorf("%w: no knowledge topic named %q in product %s", ErrTopicNotFound, name, productHistoryID)
}

// selectTopics is the product's topics named by wanted (names or history/revision IDs),
// in that order; all of them when wanted is nil.
func selectTopics(product *Product, wanted []string) ([]*KnowledgeTopic, error) {
	var available []*KnowledgeTopic
	for _, kt := range product.KnowledgeTopics() {
		if kt.ID != "" {
			available = append(available, kt)
		}
	}
	if wanted == nil {
		return available, nil
	}
	var selected []*KnowledgeTopic
	for _, key := range wanted {
		var byID, byName []*KnowledgeTopic
		for _, kt := range available {
			if key == kt.KnowledgeTopicHistoryID || key == kt.ID {
				byID = append(byID, kt)
			}
			if normalize(kt.Name) == normalize(key) {
				byName = append(byName, kt)
			}
		}
		matches := byID
		if len(matches) == 0 {
			matches = byName
		}
		if len(matches) != 1 {
			names := map[string]bool{}
			for _, kt := range available {
				names[kt.Name] = true
			}
			known := make([]string, 0, len(names))
			for n := range names {
				known = append(known, n)
			}
			sort.Strings(known)
			what := "is not in the product"
			if len(matches) > 1 {
				what = fmt.Sprintf("matches %d topics (pass its history ID)", len(matches))
			}
			list := strings.Join(known, ", ")
			if list == "" {
				list = "none"
			}
			return nil, fmt.Errorf("%w: topic %q %s at version %s. Topics: %s", ErrTopicNotFound, key, what, product.Version(), list)
		}
		dup := false
		for _, s := range selected {
			if s == matches[0] {
				dup = true
			}
		}
		if !dup {
			selected = append(selected, matches[0])
		}
	}
	return selected, nil
}

func optString(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// optTrue sends a boolean flag only when it is set, as the dashboard does.
func optTrue(b bool) *bool {
	if !b {
		return nil
	}
	return &b
}
