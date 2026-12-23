package certhub

// Live conformance tests: the SDK against a real CertHub environment. They answer what
// the unit tests cannot: does the deployed API still behave as the SDK says? They run
// nightly and on demand from .github/workflows/live-api.yml, and before a release.
//
// Skipped unless CERTHUB_LIVE=1. Configuration (environment variables):
//
//	CERTHUB_API_KEY           key of the test user (Settings -> API Keys)
//	CERTHUB_ENVIRONMENT       dev | staging | prod (default prod)
//	CERTHUB_LIVE_PRODUCT_ID   history ID of the test product the key can read
//	CERTHUB_LIVE_WRITE=1      also create, update, connect and delete records in that
//	                          product, and clean up after. Never on prod.
//
// Every record the write tests create is named "sdk-it-<run> ..." and deleted at the
// end, even when a test fails; a sweep at the start deletes what an interrupted run left
// behind (sdk-it- records older than an hour). Only records the tests created themselves
// are ever linked, so nothing else in the tenant is touched.

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

func liveClient(t *testing.T) (*Client, string) {
	t.Helper()
	if os.Getenv("CERTHUB_LIVE") != "1" {
		t.Skip("live tests need CERTHUB_LIVE=1")
	}
	productID := os.Getenv("CERTHUB_LIVE_PRODUCT_ID")
	if productID == "" {
		t.Fatal("CERTHUB_LIVE_PRODUCT_ID is not set")
	}
	c, err := New(Options{})
	if err != nil {
		t.Fatal(err)
	}
	return c, productID
}

func TestLiveReadPath(t *testing.T) {
	c, productID := liveClient(t)

	products, err := c.Products.List(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, p := range products {
		found = found || p.ProductHistoryID == productID
	}
	if !found {
		t.Fatalf("the key does not see the test product %s", productID)
	}

	product, err := c.Products.Get(ctx, productID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if product.Version() == "" || len(product.KnowledgeUnits) == 0 {
		t.Fatalf("product %q has no version or knowledge units", product.Name)
	}

	// The generated client against the same API: strict models, so a schema drift fails here.
	strict, err := c.API.TechDoc.GetProductWithResponse(ctx, productID, nil)
	if err != nil || strict.JSON200 == nil {
		t.Fatalf("generated GetProduct: %v (status %d)", err, strict.StatusCode())
	}

	topics, err := c.KnowledgeTopics.List(ctx, TopicFilter{ProductHistoryID: productID})
	if err != nil || len(topics) == 0 {
		t.Fatalf("topics: %v (%d)", err, len(topics))
	}
	var withRecords *KnowledgeTopic
	var recs []*Record
	for _, kt := range topics {
		if kt.Type != "multi_record" || kt.ID == "" {
			continue
		}
		if recs, err = c.Records.List(ctx, RecordFilter{TopicID: kt.ID}); err != nil {
			t.Fatal(err)
		}
		if len(recs) > 0 {
			withRecords = kt
			break
		}
	}
	if withRecords == nil {
		t.Fatal("no multi-record topic of the test product has records")
	}
	full, err := c.KnowledgeTopics.Get(ctx, withRecords.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	_ = recs[0].Values(full.Fields())

	// A history ID where a revision ID is expected: an empty list, not an error.
	if none, err := c.Records.List(ctx, RecordFilter{TopicID: withRecords.KnowledgeTopicHistoryID}); err != nil || len(none) != 0 {
		t.Fatalf("history ID as topic: %v, %d records", err, len(none))
	}
	byID, err := c.Records.List(ctx, RecordFilter{IDs: []string{recs[0].ID}})
	if err != nil || len(byID) != 1 {
		t.Fatalf("by id: %v, %d", err, len(byID))
	}
	if _, err := c.Traces.List(ctx, recs[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Traces.Batch(ctx, []string{recs[0].ID}); err != nil {
		t.Fatal(err)
	}
	snap, err := c.Snapshot(ctx, productID, &SnapshotOptions{Topics: []string{withRecords.KnowledgeTopicHistoryID}})
	if err != nil {
		t.Fatal(err)
	}
	if snap.Item(recs[0].ID) == nil {
		t.Fatalf("record %s is not in the snapshot", recs[0].ID)
	}
	if _, err := c.Records.Get(ctx, "000000000000000000000000"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown record: %v", err)
	}
}

func TestLiveQMS(t *testing.T) {
	c, _ := liveClient(t)
	if c.Tenant == "" {
		t.Skip("the key names no tenant")
	}
	sops, err := c.API.QMS.ListSopsWithResponse(ctx, nil)
	if err != nil || sops.JSON200 == nil {
		t.Fatalf("SOPs: %v", err)
	}
	wis, err := c.API.QMS.ListWorkInstructionsWithResponse(ctx, nil)
	if err != nil || wis.JSON200 == nil {
		t.Fatalf("work instructions: %v", err)
	}
}

// --- write path -----------------------------------------------------------------------

const livePrefix = "sdk-it-"

func runName(t *testing.T) string {
	b := make([]byte, 2)
	_, _ = rand.Read(b)
	return livePrefix + time.Now().UTC().Format("20060102150405") + "-" + hex.EncodeToString(b) + "-go"
}

// useCasePair is two multi-record topics a use case of the product links, and the relation's name.
func useCasePair(t *testing.T, c *Client, productID string) (*KnowledgeTopic, *KnowledgeTopic, string) {
	t.Helper()
	product, err := c.Products.Get(ctx, productID, nil)
	if err != nil {
		t.Fatal(err)
	}
	byHistory := map[string]*KnowledgeTopic{}
	var order []*KnowledgeTopic
	for _, kt := range product.KnowledgeTopics() {
		if kt.Type == "multi_record" && kt.ID != "" {
			byHistory[kt.KnowledgeTopicHistoryID] = kt
			order = append(order, kt)
		}
	}
	for _, kt := range order {
		full, err := c.KnowledgeTopics.Get(ctx, kt.ID, true)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range full.Relations() {
			if target := byHistory[r.TargetKnowledgeTopicHistoryID]; target != nil && target.KnowledgeTopicHistoryID != kt.KnowledgeTopicHistoryID {
				return full, target, r.RelationName
			}
		}
	}
	t.Fatal("no use case in the test product links two multi-record topics")
	return nil, nil, ""
}

func textField(t *testing.T, kt *KnowledgeTopic) string {
	t.Helper()
	for _, f := range kt.Fields().All() {
		if f.Type == "textfield" || f.Type == "textarea" {
			return f.Name()
		}
	}
	t.Fatalf("%q has no text field to write into", kt.Name)
	return ""
}

func createdAt(r *Record) (time.Time, bool) {
	var raw struct {
		AuditInfo struct {
			TimestampCreated string `json:"timestamp_created"`
		} `json:"audit_info"`
	}
	if json.Unmarshal(r.Raw, &raw) != nil || raw.AuditInfo.TimestampCreated == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999"} {
		if when, err := time.Parse(layout, raw.AuditInfo.TimestampCreated); err == nil {
			return when, true
		}
	}
	return time.Time{}, false
}

func TestLiveWritePath(t *testing.T) {
	c, productID := liveClient(t)
	if os.Getenv("CERTHUB_LIVE_WRITE") != "1" {
		t.Skip("live write tests need CERTHUB_LIVE_WRITE=1")
	}
	source, target, relation := useCasePair(t, c, productID)
	run := runName(t)

	// Sweep what interrupted runs left behind.
	for _, kt := range []*KnowledgeTopic{source, target} {
		stale, err := c.Records.All(ctx, RecordFilter{TopicID: kt.ID, NameContains: livePrefix})
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range stale {
			if when, ok := createdAt(r); ok && strings.HasPrefix(r.Name, livePrefix) && time.Since(when) > time.Hour {
				_ = c.Records.Delete(ctx, r.ID)
			}
		}
	}

	var created []string
	track := func(r *Record, err error) *Record {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		created = append(created, r.ID)
		return r
	}
	t.Cleanup(func() {
		for _, id := range created {
			if err := c.Records.Delete(ctx, id); err != nil && !errors.Is(err, ErrNotFound) {
				t.Errorf("cleanup %s: %v", id, err)
			}
		}
		for _, id := range created {
			if _, err := c.Records.Get(ctx, id); !errors.Is(err, ErrNotFound) {
				t.Errorf("record %s still exists (%v)", id, err)
			}
		}
	})

	field := textField(t, source)
	t.Run("create read update by field name", func(t *testing.T) {
		rec := track(c.Records.Create(ctx, source, RecordInput{Name: run + " create", Values: map[string]any{field: run + " v1"}}))
		if rec.KnowledgeTopicID() != source.ID {
			t.Fatalf("topic %s, want %s", rec.KnowledgeTopicID(), source.ID)
		}
		got, err := c.Records.Get(ctx, rec.ID)
		if err != nil || got.Values(source.Fields())[field] != run+" v1" {
			t.Fatalf("read back: %v %v", err, got)
		}
		updated, err := c.Records.Update(ctx, got, RecordInput{Values: map[string]any{field: run + " v2"}}, source)
		if err != nil || updated.Values(source.Fields())[field] != run+" v2" {
			t.Fatalf("update: %v", err)
		}
	})

	t.Run("upsert creates once then updates", func(t *testing.T) {
		key := run + " upsert"
		first, err := c.Records.Upsert(ctx, source, map[string]any{field: key}, RecordInput{Name: key})
		if err != nil {
			t.Fatal(err)
		}
		track(first.Record, nil)
		again, err := c.Records.Upsert(ctx, source, map[string]any{field: key}, RecordInput{Name: key})
		if err != nil {
			t.Fatal(err)
		}
		renamed, err := c.Records.Upsert(ctx, source, map[string]any{field: key}, RecordInput{Name: key + " renamed"})
		if err != nil {
			t.Fatal(err)
		}
		eq(t, "actions", []UpsertAction{first.Action, again.Action, renamed.Action}, []UpsertAction{Created, Unchanged, Updated})
		eq(t, "same record", []string{again.Record.ID, renamed.Record.ID}, []string{first.Record.ID, first.Record.ID})
	})

	t.Run("connect like the use-case column then snapshot", func(t *testing.T) {
		a := track(c.Records.Create(ctx, source, RecordInput{Name: run + " source"}))
		b := track(c.Records.Create(ctx, target, RecordInput{Name: run + " target"}))
		conn, err := c.Connect(ctx, a.ID, b.ID, "")
		if err != nil {
			t.Fatal(err)
		}
		eq(t, "relation", conn.Relation.RelationName, relation)
		eq(t, "relation type", conn.Trace.RelationType, UseCaseRelationType)
		snap, err := c.Snapshot(ctx, productID, &SnapshotOptions{Topics: []string{source.KnowledgeTopicHistoryID, target.KnowledgeTopicHistoryID}})
		if err != nil {
			t.Fatal(err)
		}
		item := snap.Item(a.ID)
		if item == nil {
			t.Fatal("new record is not in the snapshot")
		}
		eq(t, "linked", ids(item.Linked(relation, "")), []string{b.ID})
	})
}
