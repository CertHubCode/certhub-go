package certhub

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
)

// A Snapshot is a consistent, joined view of a product: topics, records and the traces
// between them. It is the aggregation every integration otherwise writes by hand:
//
//  1. Tech Doc GET /products/{id}: every knowledge unit of the product at one version,
//     and every topic in it, with its revision ID and form schema. History IDs in,
//     revision IDs resolved once, so the run sees one snapshot.
//  2. Tech Doc GET /kt/{id}?include_use_case_config=true per selected topic: the use-case
//     relations ("Verified By" -> Verification), used to name trace edges.
//  3. Records GET /records/paginated per selected topic.
//  4. Tracer POST /traces/batch/list for every record, chunked.
//
// Steps 2 and 3 run with a small bounded number of goroutines (the docs ask for no
// unbounded parallelism). Then records are joined: Item.Values by certhub-key, Item.Links
// with the relation name from the source topic's use case.
type Snapshot struct {
	Product *Product
	Topics  []*TopicSnapshot
	items   map[string]*Item
	order   []*Item
}

// TopicSnapshot is one topic of a Snapshot with its items.
type TopicSnapshot struct {
	Topic     *KnowledgeTopic
	Items     []*Item
	Relations []UseCaseRelation
}

// Name is the topic's name.
func (t *TopicSnapshot) Name() string { return t.Topic.Name }

// Get is the item with this record ID or name; with field, the item whose field (by
// certhub-key) has this value.
func (t *TopicSnapshot) Get(value, field string) (*Item, error) {
	for _, item := range t.Items {
		if field == "" && (value == item.ID() || value == item.Name()) {
			return item, nil
		}
		if field != "" && fmt.Sprint(item.Values[field]) == value && item.Values[field] != nil {
			return item, nil
		}
	}
	return nil, fmt.Errorf("certhub: no item %q in %q", value, t.Name())
}

// Item is a record with its topic, its fields by certhub-key and its traces.
type Item struct {
	Record *Record
	Topic  *KnowledgeTopic
	Values map[string]any
	Links  []*TraceLink
}

func (i *Item) ID() string   { return i.Record.ID }
func (i *Item) Name() string { return i.Record.Name }

// Linked is the linked items in the snapshot, by relation name ("Verified By") and/or
// target topic name; "" matches any.
func (i *Item) Linked(relation, topic string) []*Item {
	var out []*Item
	seen := map[*Item]bool{}
	for _, l := range i.Links {
		if l.Target == nil {
			continue
		}
		if relation != "" && normalize(l.Relation) != normalize(relation) {
			continue
		}
		if topic != "" && normalize(l.Target.Topic.Name) != normalize(topic) {
			continue
		}
		if !seen[l.Target] {
			seen[l.Target] = true
			out = append(out, l.Target)
		}
	}
	return out
}

// TraceLink is one trace from an item, seen from that item.
//
// Relation is the use-case relation's name as the dashboard shows it ("Verified By"):
// the relation the source topic's use case defines towards the target's topic, whatever
// edge type the trace is stored with (the use-case columns store connected_within_use_case;
// older and imported data links the same topics with is_related). "" when the use case
// defines none. InUseCase is the strict test. Target is the linked item when it is in the
// snapshot, else nil (TargetID/TargetType still say what it is).
type TraceLink struct {
	Source       *Item
	TargetID     string
	TargetType   string
	RelationType string
	Relation     string
	Target       *Item
	TraceID      string
}

// InUseCase: stored the way the use-case columns store it.
func (l *TraceLink) InUseCase() bool { return l.RelationType == UseCaseRelationType }

// Version is the product version the snapshot was taken at.
func (s *Snapshot) Version() string { return s.Product.Version() }

// Topic is the snapshot's topic called name.
func (s *Snapshot) Topic(name string) (*TopicSnapshot, error) {
	var matches []*TopicSnapshot
	names := make([]string, len(s.Topics))
	for i, t := range s.Topics {
		names[i] = t.Name()
		if normalize(t.Name()) == normalize(name) {
			matches = append(matches, t)
		}
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	what := "is not in this snapshot"
	if len(matches) > 1 {
		what = "is ambiguous"
	}
	return nil, fmt.Errorf("%w: topic %q %s. Topics: %s", ErrTopicNotFound, name, what, strings.Join(names, ", "))
}

// Item is the item of a record, or nil.
func (s *Snapshot) Item(recordID string) *Item { return s.items[recordID] }

// Items is every item, topic by topic.
func (s *Snapshot) Items() []*Item { return append([]*Item(nil), s.order...) }

// Coverage says which items of one topic link to at least one item of another.
type Coverage struct {
	SourceTopic, TargetTopic string
	Covered, Uncovered       []*Item
}

// Ratio is covered / total (1 for an empty source topic).
func (c *Coverage) Ratio() float64 {
	total := len(c.Covered) + len(c.Uncovered)
	if total == 0 {
		return 1
	}
	return float64(len(c.Covered)) / float64(total)
}

func (c *Coverage) String() string {
	return fmt.Sprintf("%s -> %s: %d/%d covered", c.SourceTopic, c.TargetTopic, len(c.Covered), len(c.Covered)+len(c.Uncovered))
}

// Coverage is e.g. Coverage("System Requirements", "Verification", ""): the completeness
// check. relation narrows it to one use-case relation name.
func (s *Snapshot) Coverage(sourceTopic, targetTopic, relation string) (*Coverage, error) {
	source, err := s.Topic(sourceTopic)
	if err != nil {
		return nil, err
	}
	target, err := s.Topic(targetTopic)
	if err != nil {
		return nil, err
	}
	c := &Coverage{SourceTopic: source.Name(), TargetTopic: target.Name()}
	for _, item := range source.Items {
		if len(item.Linked(relation, target.Name())) > 0 {
			c.Covered = append(c.Covered, item)
		} else {
			c.Uncovered = append(c.Uncovered, item)
		}
	}
	return c, nil
}

// MatrixRow is one item of the source topic with its linked items of the target topic.
type MatrixRow struct {
	Item   *Item
	Linked []*Item
}

// Matrix is one row per item of sourceTopic with its linked items of targetTopic.
func (s *Snapshot) Matrix(sourceTopic, targetTopic string) ([]MatrixRow, error) {
	source, err := s.Topic(sourceTopic)
	if err != nil {
		return nil, err
	}
	target, err := s.Topic(targetTopic)
	if err != nil {
		return nil, err
	}
	rows := make([]MatrixRow, len(source.Items))
	for i, item := range source.Items {
		rows[i] = MatrixRow{Item: item, Linked: item.Linked("", target.Name())}
	}
	return rows, nil
}

// MarshalJSON writes the same document as the Python SDK's Snapshot.to_json().
func (s *Snapshot) MarshalJSON() ([]byte, error) {
	type link struct {
		TargetID     string  `json:"target_id"`
		TargetType   string  `json:"target_type"`
		TargetTopic  *string `json:"target_topic"`
		Relation     *string `json:"relation"`
		RelationType string  `json:"relation_type"`
		TraceID      *string `json:"trace_id"`
	}
	type item struct {
		ID     string         `json:"id"`
		Name   string         `json:"name"`
		Topic  string         `json:"topic"`
		Values map[string]any `json:"values"`
		Links  []link         `json:"links"`
	}
	type relation struct {
		Name        string `json:"name"`
		TargetTopic string `json:"target_topic"`
	}
	type topic struct {
		Name      string     `json:"name"`
		ID        string     `json:"id"`
		HistoryID string     `json:"history_id"`
		Fields    []string   `json:"fields"`
		Relations []relation `json:"relations"`
		Items     []item     `json:"items"`
	}
	var productVersion *string
	if v := s.Version(); v != "" {
		productVersion = &v
	}
	doc := struct {
		Product struct {
			Name             string  `json:"name"`
			ProductHistoryID string  `json:"product_history_id"`
			Version          *string `json:"version"`
		} `json:"product"`
		Topics []topic `json:"topics"`
	}{}
	doc.Product.Name, doc.Product.ProductHistoryID, doc.Product.Version = s.Product.Name, s.Product.ProductHistoryID, productVersion
	doc.Topics = []topic{}
	for _, t := range s.Topics {
		out := topic{Name: t.Name(), ID: t.Topic.ID, HistoryID: t.Topic.KnowledgeTopicHistoryID, Fields: []string{}, Relations: []relation{}, Items: []item{}}
		for _, f := range t.Topic.Fields().All() {
			out.Fields = append(out.Fields, f.Name())
		}
		for _, r := range t.Relations {
			out.Relations = append(out.Relations, relation{r.RelationName, r.TargetKnowledgeTopicName})
		}
		for _, it := range t.Items {
			o := item{ID: it.ID(), Name: it.Name(), Topic: t.Name(), Values: it.Values, Links: []link{}}
			for _, l := range it.Links {
				ol := link{TargetID: l.TargetID, TargetType: l.TargetType, RelationType: l.RelationType}
				if l.Target != nil {
					name := l.Target.Topic.Name
					ol.TargetTopic = &name
				}
				if l.Relation != "" {
					rel := l.Relation
					ol.Relation = &rel
				}
				if l.TraceID != "" {
					id := l.TraceID
					ol.TraceID = &id
				}
				o.Links = append(o.Links, ol)
			}
			out.Items = append(out.Items, o)
		}
		doc.Topics = append(doc.Topics, out)
	}
	return json.Marshal(doc)
}

// SnapshotOptions configure Client.Snapshot.
type SnapshotOptions struct {
	// Topics are names or history IDs; all topics of the product when nil (one Records
	// call per topic, so name the ones you need).
	Topics []string
	// Version pins the product version ("1.2"); the latest when empty. Every topic is
	// taken at that version, so the run sees one snapshot.
	Version string
	// LatestApproved takes the latest approved version instead of the latest.
	LatestApproved bool
	// IncludeFamilies also takes the knowledge units the product shares through its
	// product families (a use case can link across them).
	IncludeFamilies bool
	// SkipTraces leaves out the traces (Tracer and the topics' use-case relations).
	SkipTraces bool
	// MaxWorkers is the number of requests in flight while loading topics; 4 when zero.
	MaxWorkers int
}

// Snapshot is everything about a product's topics in one consistent, joined view.
//
//	snap, err := ch.Snapshot(ctx, productID, &certhub.SnapshotOptions{Topics: []string{"System Requirements", "Verification"}})
//	reqs, _ := snap.Topic("System Requirements")
//	req, _ := reqs.Get("SR-001", "req-id")
//	verified := req.Linked("Verified By", "")
//	cov, _ := snap.Coverage("System Requirements", "Verification", "")
func (c *Client) Snapshot(ctx context.Context, productHistoryID string, opts *SnapshotOptions) (*Snapshot, error) {
	if opts == nil {
		opts = &SnapshotOptions{}
	}
	product, err := c.Products.Get(ctx, productHistoryID, &ProductOptions{
		Version: opts.Version, LatestApproved: opts.LatestApproved, IncludeFamilies: opts.IncludeFamilies,
	})
	if err != nil {
		return nil, err
	}
	selected, err := selectTopics(product, opts.Topics)
	if err != nil {
		return nil, err
	}
	workers := opts.MaxWorkers
	if workers <= 0 {
		workers = 4
	}

	topics := make([]*TopicSnapshot, len(selected))
	errs := make([]error, len(selected))
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	sem := make(chan struct{}, workers)
	var wg sync.WaitGroup
	for i, kt := range selected {
		wg.Add(1)
		go func(i int, kt *KnowledgeTopic) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			ts := &TopicSnapshot{Topic: kt}
			if !opts.SkipTraces {
				full, err := c.KnowledgeTopics.Get(ctx, kt.ID, true)
				if err != nil {
					errs[i] = err
					cancel()
					return
				}
				ts.Relations = full.Relations()
			}
			recs, err := c.Records.All(ctx, RecordFilter{TopicID: kt.ID})
			if err != nil {
				errs[i] = err
				cancel()
				return
			}
			fields := kt.Fields()
			for _, r := range recs {
				ts.Items = append(ts.Items, &Item{Record: r, Topic: kt, Values: r.Values(fields)})
			}
			topics[i] = ts
		}(i, kt)
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return nil, err
		}
	}

	snap := &Snapshot{Product: product, Topics: topics, items: map[string]*Item{}}
	for _, t := range topics {
		for _, item := range t.Items {
			if _, dup := snap.items[item.ID()]; !dup {
				snap.order = append(snap.order, item)
			}
			snap.items[item.ID()] = item
		}
	}
	if !opts.SkipTraces && len(snap.order) > 0 {
		ids := make([]string, len(snap.order))
		for i, item := range snap.order {
			ids[i] = item.ID()
		}
		results, err := c.Traces.Batch(ctx, ids)
		if err != nil {
			return nil, err
		}
		snap.joinTraces(results)
	}
	return snap, nil
}

type neighbour struct{ targetID, targetType, relationType, traceID string }

// neighbours reads both shapes Tracer sends: target_node_map (documented) and edges, whose
// endpoints are full nodes keyed node_id although the schema types them as {id, collection}.
func neighbours(result *ConnectedNodes, sourceID string) []neighbour {
	var out []neighbour
	for _, l := range result.Links() {
		out = append(out, neighbour{l.Node.NodeID, l.Node.Type, l.RelationType, l.TraceID})
	}
	for _, edge := range result.Edges {
		a, b := endID(edge["source_node"]), endID(edge["target_node"])
		if a != sourceID && b != sourceID {
			continue
		}
		other := a
		if a == sourceID {
			other = b
		}
		if other == "" {
			continue
		}
		var relationTypes []string
		switch rt := edge["relation_type"].(type) {
		case string:
			relationTypes = []string{rt}
		case []any:
			for _, x := range rt {
				if s, ok := x.(string); ok {
					relationTypes = append(relationTypes, s)
				}
			}
		}
		traceID, _ := edge["_id"].(string)
		for _, rt := range relationTypes {
			out = append(out, neighbour{other, "Record", rt, traceID})
		}
	}
	return out
}

func endID(node any) string {
	m, ok := node.(map[string]any)
	if !ok {
		return ""
	}
	if s, ok := m["node_id"].(string); ok && s != "" {
		return s
	}
	s, _ := m["id"].(string)
	return s
}

func (s *Snapshot) joinTraces(results map[string]*ConnectedNodes) {
	for _, item := range s.order {
		result := results[item.ID()]
		if result == nil {
			continue
		}
		seen := map[[2]string]bool{}
		for _, n := range neighbours(result, item.ID()) {
			key := [2]string{n.targetID, n.relationType}
			if n.targetID == item.ID() || seen[key] {
				continue
			}
			seen[key] = true
			target := s.items[n.targetID]
			relation := ""
			if target != nil {
				relation = s.relationName(item, target)
			}
			item.Links = append(item.Links, &TraceLink{
				Source: item, TargetID: n.targetID, TargetType: n.targetType,
				RelationType: n.relationType, Relation: relation, Target: target, TraceID: n.traceID,
			})
		}
	}
}

// relationName is the source topic's use-case column that points at the target's topic, by history ID.
func (s *Snapshot) relationName(source, target *Item) string {
	var names []string
	for _, t := range s.Topics {
		if t.Topic != source.Topic {
			continue
		}
		for _, r := range t.Relations {
			if r.TargetKnowledgeTopicHistoryID != "" && r.TargetKnowledgeTopicHistoryID == target.Topic.KnowledgeTopicHistoryID {
				names = append(names, r.RelationName)
			}
		}
	}
	return strings.Join(names, " / ")
}
