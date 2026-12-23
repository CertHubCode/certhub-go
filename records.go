package certhub

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"

	"github.com/CertHubCode/certhub-go/api/records"
)

// Records reads and writes the rows inside knowledge topics (Records API).
type Records struct {
	t      *transport
	topics *KnowledgeTopics
	units  *KnowledgeUnits
}

// RecordFilter selects records. Set at least one field: an unfiltered list reads the whole tenant.
type RecordFilter struct {
	// TopicID is the knowledge topic's revision ID. An empty result most often means a
	// KT history ID was passed instead.
	TopicID string
	// IDs lists records by id.
	IDs []string
	// ProductHistoryID filters on the records' linked_product, which only records written
	// through the API carry: the dashboard leaves it empty, so it misses most records.
	// For everything in a product use Client.Snapshot.
	ProductHistoryID string
	// GlobalElementID: the entries of a Global Element.
	GlobalElementID string
	// NameContains is a case-insensitive partial match on the record name. Only Each and
	// All (the paged endpoint) support it; combine it with a topic.
	NameContains string
}

func (f RecordFilter) empty() bool {
	return f.TopicID == "" && f.IDs == nil && f.ProductHistoryID == "" && f.GlobalElementID == "" && f.NameContains == ""
}

func (f RecordFilter) idIn() (*string, error) {
	if f.IDs == nil {
		return nil, nil
	}
	if len(f.IDs) == 0 {
		return nil, fmt.Errorf("certhub: RecordFilter.IDs is empty")
	}
	s := strings.Join(f.IDs, ",")
	return &s, nil
}

// List is the records matching filter, in one call (GET /records/). For big topics use All.
func (r *Records) List(ctx context.Context, filter RecordFilter) ([]*Record, error) {
	if filter.empty() {
		return nil, fmt.Errorf("certhub: pass a topic, ids or another filter: an unfiltered list reads the whole tenant")
	}
	if filter.NameContains != "" {
		return nil, fmt.Errorf("certhub: RecordFilter.NameContains works only with Records.Each and Records.All")
	}
	ids, err := filter.idIn()
	if err != nil {
		return nil, err
	}
	params := &records.ListRecordsParams{
		ContextKnowledgeUnitTopicID: optString(filter.TopicID),
		IDIn:                        ids,
		ContextLinkedProduct:        optString(filter.ProductHistoryID),
		ContextGlobalElementID:      optString(filter.GlobalElementID),
	}
	var out []*Record
	err = r.t.call(ctx, "records", func(s string) (*http.Request, error) {
		return records.NewListRecordsRequest(s, params)
	}, &out)
	return out, err
}

// Each pages through the records matching filter (GET /records/paginated) and calls fn for
// each one; it stops at the first error fn returns.
func (r *Records) Each(ctx context.Context, filter RecordFilter, fn func(*Record) error) error {
	if filter.empty() {
		return fmt.Errorf("certhub: pass a topic, ids or another filter: an unfiltered list reads the whole tenant")
	}
	ids, err := filter.idIn()
	if err != nil {
		return err
	}
	const pageSize = 200
	skip := 0
	for {
		limit, from := pageSize, skip
		params := &records.ListRecordsPaginatedParams{
			ContextKnowledgeUnitTopicID: optString(filter.TopicID),
			IDIn:                        ids,
			ContextLinkedProduct:        optString(filter.ProductHistoryID),
			ContextGlobalElementID:      optString(filter.GlobalElementID),
			Name:                        optString(filter.NameContains),
			Skip:                        &from,
			Limit:                       &limit,
		}
		var page struct {
			Items   []*Record `json:"items"`
			HasMore bool      `json:"has_more"`
		}
		err := r.t.call(ctx, "records", func(s string) (*http.Request, error) {
			return records.NewListRecordsPaginatedRequest(s, params)
		}, &page)
		if err != nil {
			return err
		}
		for _, rec := range page.Items {
			if err := fn(rec); err != nil {
				return err
			}
		}
		skip += len(page.Items)
		if !page.HasMore || len(page.Items) == 0 {
			return nil
		}
	}
}

// All is every record matching filter, paged (GET /records/paginated).
func (r *Records) All(ctx context.Context, filter RecordFilter) ([]*Record, error) {
	var out []*Record
	err := r.Each(ctx, filter, func(rec *Record) error {
		out = append(out, rec)
		return nil
	})
	return out, err
}

// Get is one record.
func (r *Records) Get(ctx context.Context, recordID string) (*Record, error) {
	var out Record
	err := r.t.call(ctx, "records", func(s string) (*http.Request, error) {
		return records.NewReadRecordRequest(s, recordID)
	}, &out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// RecordInput is what to write into a record.
type RecordInput struct {
	Name string
	// Values are keyed by certhub-key (or label) and translated to the form's opaque keys.
	Values map[string]any
	// Data is passed as-is (raw form keys).
	Data map[string]any
}

// Prepare is the exact POST /records/ body Create would send, without sending it: for
// dry runs. It reads the topic and its knowledge unit like Create does, and returns the
// same errors (an unknown certhub-key) before anything is written.
func (r *Records) Prepare(ctx context.Context, topic *KnowledgeTopic, in RecordInput) (map[string]any, error) {
	kt, err := r.fullTopic(ctx, topic)
	if err != nil {
		return nil, err
	}
	data := copyMap(in.Data)
	if len(in.Values) > 0 {
		form, err := kt.Fields().ToForm(in.Values)
		if err != nil {
			return nil, err
		}
		for k, v := range form {
			data[k] = v
		}
	}
	recordContext, err := r.context(ctx, kt)
	if err != nil {
		return nil, err
	}
	return map[string]any{"name": in.Name, "form": map[string]any{}, "data": data, "context": recordContext}, nil
}

// Create creates a record in a knowledge topic. The KU revision ID and product history ID
// the record context needs are resolved from the topic, which otherwise takes three calls.
func (r *Records) Create(ctx context.Context, topic *KnowledgeTopic, in RecordInput) (*Record, error) {
	payload, err := r.Prepare(ctx, topic, in)
	if err != nil {
		return nil, err
	}
	var out Record
	err = r.t.call(ctx, "records", func(s string) (*http.Request, error) {
		body, err := jsonBody(payload)
		if err != nil {
			return nil, err
		}
		return records.NewCreateNewRecordRequestWithBody(s, "application/json", body)
	}, &out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// UpsertAction says what Upsert did.
type UpsertAction string

const (
	Created   UpsertAction = "created"
	Updated   UpsertAction = "updated"
	Unchanged UpsertAction = "unchanged"
)

// UpsertResult is the record Upsert left and what it did.
type UpsertResult struct {
	Record *Record
	Action UpsertAction
}

// Upsert creates the record, or updates the one whose fields equal match: safe to re-run.
//
// The API has no idempotency key, so a retried Create makes a second record (a re-run
// release job). Upsert looks for a record in the topic whose match fields (by certhub-key)
// have these values first:
//
//   - none: creates one with match + in.Values;
//   - one: updates its name and fields if anything differs, else leaves it alone;
//   - several: returns a *DuplicateRecordsError, never guesses.
//
// It is not atomic: two runs at the same moment can still both create.
func (r *Records) Upsert(ctx context.Context, topic *KnowledgeTopic, match map[string]any, in RecordInput) (*UpsertResult, error) {
	if len(match) == 0 {
		return nil, fmt.Errorf("certhub: match must name at least one field")
	}
	kt, err := r.fullTopic(ctx, topic)
	if err != nil {
		return nil, err
	}
	wanted, err := kt.Fields().ToForm(match)
	if err != nil {
		return nil, err
	}
	wanted = jsonValues(wanted)
	var existing []*Record
	err = r.Each(ctx, RecordFilter{TopicID: kt.ID}, func(rec *Record) error {
		if containsAll(rec.Data, wanted) {
			existing = append(existing, rec)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(existing) > 1 {
		recs := make([]Record, len(existing))
		for i, e := range existing {
			recs[i] = *e
		}
		return nil, &DuplicateRecordsError{Topic: kt.Name, Records: recs}
	}
	all := copyMap(match)
	for k, v := range in.Values {
		all[k] = v
	}
	if len(existing) == 0 {
		rec, err := r.Create(ctx, kt, RecordInput{Name: in.Name, Values: all, Data: in.Data})
		if err != nil {
			return nil, err
		}
		return &UpsertResult{Record: rec, Action: Created}, nil
	}
	current := existing[0]
	form, err := kt.Fields().ToForm(all)
	if err != nil {
		return nil, err
	}
	newData := copyMap(in.Data)
	for k, v := range form {
		newData[k] = v
	}
	if current.Name == in.Name && containsAll(current.Data, jsonValues(newData)) {
		return &UpsertResult{Record: current, Action: Unchanged}, nil
	}
	rec, err := r.Update(ctx, current, RecordInput{Name: in.Name, Data: newData}, kt)
	if err != nil {
		return nil, err
	}
	return &UpsertResult{Record: rec, Action: Updated}, nil
}

// Update changes a record's name and/or fields. PATCH /records/{id} replaces data as a
// whole, so the record's current data is merged with the changes. topic is needed for
// in.Values (by certhub-key) and loaded from the record when nil.
func (r *Records) Update(ctx context.Context, record *Record, in RecordInput, topic *KnowledgeTopic) (*Record, error) {
	if record == nil || record.ID == "" {
		return nil, errNoID
	}
	payload := map[string]any{}
	if in.Name != "" {
		payload["name"] = in.Name
	}
	if len(in.Values) > 0 || len(in.Data) > 0 {
		merged := copyMap(record.Data)
		for k, v := range in.Data {
			merged[k] = v
		}
		if len(in.Values) > 0 {
			if topic == nil {
				if record.KnowledgeTopicID() == "" {
					return nil, fmt.Errorf("certhub: the record has no knowledge topic; pass the topic to write by certhub-key")
				}
				var err error
				if topic, err = r.topics.Get(ctx, record.KnowledgeTopicID(), false); err != nil {
					return nil, err
				}
			}
			form, err := topic.Fields().ToForm(in.Values)
			if err != nil {
				return nil, err
			}
			for k, v := range form {
				merged[k] = v
			}
		}
		payload["data"] = merged
	}
	if len(payload) == 0 {
		return record, nil
	}
	var out Record
	err := r.t.call(ctx, "records", func(s string) (*http.Request, error) {
		body, err := jsonBody(payload)
		if err != nil {
			return nil, err
		}
		return records.NewUpdateExistingRecordRequestWithBody(s, record.ID, "application/json", body)
	}, &out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// Delete deletes a record (and, in Tracer, its traces).
func (r *Records) Delete(ctx context.Context, recordID string) error {
	return r.t.call(ctx, "records", func(s string) (*http.Request, error) {
		return records.NewDeleteExistingRecordRequest(s, recordID)
	}, nil)
}

// fullTopic is the topic with its form schema, loaded when the caller passed only an id.
func (r *Records) fullTopic(ctx context.Context, topic *KnowledgeTopic) (*KnowledgeTopic, error) {
	if topic == nil || topic.ID == "" {
		return nil, fmt.Errorf("certhub: the knowledge topic has no revision id")
	}
	if len(topic.Schema) > 0 {
		return topic, nil
	}
	return r.topics.Get(ctx, topic.ID, false)
}

func (r *Records) context(ctx context.Context, kt *KnowledgeTopic) (map[string]any, error) {
	if kt.ID == "" || kt.KnowledgeUnitHistoryID == "" {
		return nil, fmt.Errorf("certhub: the knowledge topic lacks its revision id or knowledge unit")
	}
	ku, err := r.units.Get(ctx, kt.KnowledgeUnitHistoryID, kt.KnowledgeUnitVersion, false)
	if err != nil {
		return nil, err
	}
	var product any
	if kt.ProductHistoryID != "" {
		product = kt.ProductHistoryID
	}
	return map[string]any{
		"knowledge_unit_topic_id": kt.ID,
		"knowledge_unit_id":       ku.ID,
		"linked_product":          product,
	}, nil
}

// TopicByID is a KnowledgeTopic that carries only its revision ID, for calls that take a
// topic: the SDK loads the rest when it needs it.
func TopicByID(revisionID string) *KnowledgeTopic { return &KnowledgeTopic{ID: revisionID} }

func copyMap(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// jsonValues round-trips values through JSON, so 1 (int) compares equal to the 1 (float64)
// a decoded record holds.
func jsonValues(m map[string]any) map[string]any {
	b, err := json.Marshal(m)
	if err != nil {
		return m
	}
	var out map[string]any
	if json.Unmarshal(b, &out) != nil {
		return m
	}
	return out
}

func containsAll(data, wanted map[string]any) bool {
	for k, v := range wanted {
		if !reflect.DeepEqual(data[k], v) {
			return false
		}
	}
	return true
}
