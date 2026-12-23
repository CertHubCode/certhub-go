package certhub

import (
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func kuPayload(topics ...any) map[string]any {
	return map[string]any{
		"id": "ku-rev-1", "knowledge_unit_name": "Release Records", "knowledge_unit_history_id": "ku-hist-1",
		"product_history_id": "prod-hist-1", "major_version": 1, "minor_version": 0, "knowledge_topics": nonNil(topics),
	}
}

func params(s sent) map[string]string {
	out := map[string]string{}
	for k, v := range s.Params {
		out[k] = strings.Join(v, ",")
	}
	return out
}

func eq(t *testing.T, what string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s:\n got  %#v\n want %#v", what, got, want)
	}
}

// asJSON compares the JSON form, so map[string]any and decoded bodies compare equal.
func asJSON(t *testing.T, what string, got, want any) {
	t.Helper()
	if g, w := mustJSON(t, got), mustJSON(t, want); g != w {
		t.Fatalf("%s:\n got  %s\n want %s", what, g, w)
	}
}

func TestProductsListNestsUnitsAndTopics(t *testing.T) {
	f := newFake(t)
	f.on("techdoc", "GET", "/products/", map[string]any{"products": []any{map[string]any{
		"_id": "prod-rev-1", "name": "Sterilisator 20A", "product_history_id": "prod-hist-1",
		"major_version": 2, "minor_version": 1, "is_latest_approved": true, "some_new_field": "kept",
		"knowledge_units": []any{kuPayload(ktPayload("kt-rev-1", "Release Record", "kt-hist-1", nil, nil))},
	}}})
	products, err := f.client(t).Products.List(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	p := products[0]
	eq(t, "product", []string{p.Name, p.ID, p.Version()}, []string{"Sterilisator 20A", "prod-rev-1", "2.1"})
	var extra struct {
		SomeNewField string `json:"some_new_field"`
	}
	_ = json.Unmarshal(p.Raw, &extra)
	eq(t, "unknown field kept in Raw", extra.SomeNewField, "kept")
	eq(t, "topics", p.KnowledgeTopics()[0].Name, "Release Record")
	eq(t, "unit version", p.KnowledgeUnits[0].Version(), "1.0")
}

func TestSlimProductList(t *testing.T) {
	// What dev really sends: units as bare references, not omitted as documented.
	f := newFake(t)
	f.on("techdoc", "GET", "/products/slim", map[string]any{"products": []any{map[string]any{
		"name": "P", "product_history_id": "p", "knowledge_units": []any{map[string]any{"_id": "ku-1"}}, "product_families": []any{},
	}}})
	products, err := f.client(t).Products.List(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	eq(t, "units", len(products[0].KnowledgeUnits), 0)
	eq(t, "path", f.calls("")[0].Path, "/products/slim")
}

func TestProductGetByHistoryID(t *testing.T) {
	f := newFake(t)
	f.on("techdoc", "GET", "/products/prod-hist-1", map[string]any{"name": "P", "product_history_id": "prod-hist-1", "_id": "r"})
	p, err := f.client(t).Products.Get(ctx, "prod-hist-1", &ProductOptions{LatestApproved: true})
	if err != nil {
		t.Fatal(err)
	}
	eq(t, "name", p.Name, "P")
	eq(t, "params", params(f.calls("")[0]), map[string]string{"latest_approved": "true"})
}

func TestKnowledgeUnitGetResolvesARevision(t *testing.T) {
	f := newFake(t)
	f.on("techdoc", "GET", "/ku/ku-hist-1", kuPayload())
	ku, err := f.client(t).KnowledgeUnits.Get(ctx, "ku-hist-1", "1.0", false)
	if err != nil {
		t.Fatal(err)
	}
	eq(t, "id", ku.ID, "ku-rev-1")
	eq(t, "params", params(f.calls("")[0]), map[string]string{"version": "1.0"})
}

func TestTopicsListNeedsUnitAndVersionTogether(t *testing.T) {
	f := newFake(t)
	if _, err := f.client(t).KnowledgeTopics.List(ctx, TopicFilter{KnowledgeUnitHistoryID: "ku-hist-1"}); err == nil {
		t.Fatal("no error")
	}
	eq(t, "calls", len(f.calls("")), 0)
}

func TestTopicsFindByNamePrefersTheProductsOwnTopic(t *testing.T) {
	f := newFake(t)
	family := ktPayload("family-kt", "System  Requirements", "h1", nil, nil)
	family["product_history_id"] = "family-hist"
	f.on("techdoc", "GET", "/kt/", []any{family, ktPayload("own-kt", "System Requirements", "h2", nil, nil)})
	c := f.client(t)
	kt, err := c.KnowledgeTopics.Find(ctx, "prod-hist-1", "system requirements")
	if err != nil {
		t.Fatal(err)
	}
	eq(t, "id", kt.ID, "own-kt")
	if _, err := c.KnowledgeTopics.Find(ctx, "prod-hist-1", "Hazards"); !errors.Is(err, ErrTopicNotFound) {
		t.Fatalf("got %v", err)
	}
}

func TestTopicVersionsInOneCall(t *testing.T) {
	f := newFake(t)
	entry := map[string]any{
		"kt_revision_id": "kt-r2", "kt_history_id": "kt-h", "kt_name": "Hazards", "ku_revision_id": "ku-r2",
		"ku_history_id": "ku-h", "ku_version": "1.1", "is_approved": true, "type": "multi_record",
	}
	f.on("techdoc", "POST", "/kt/versions/batch", map[string]any{
		"items": []any{map[string]any{"knowledge_topic_id": "kt-r1", "knowledge_unit_history_id": "ku-h",
			"knowledge_topic_history_id": "kt-h", "versions": []any{entry}}},
		"missing_ids": []any{"gone"},
	})
	c := f.client(t)
	versions, err := c.KnowledgeTopics.Versions(ctx, "kt-r1", "gone")
	if err != nil {
		t.Fatal(err)
	}
	if len(versions) != 1 || versions["kt-r1"][0].KUVersion != "1.1" || !versions["kt-r1"][0].IsApproved {
		t.Fatalf("versions %+v", versions)
	}
	asJSON(t, "body", f.calls("")[0].JSON, map[string]any{"knowledge_topic_ids": []string{"kt-r1", "gone"}})
	if empty, _ := c.KnowledgeTopics.Versions(ctx); len(empty) != 0 || len(f.calls("")) != 1 {
		t.Fatal("no ids should send nothing")
	}
}

func TestTopicFieldsMapCertHubKeysLabelsAndNestedComponents(t *testing.T) {
	var kt KnowledgeTopic
	if err := json.Unmarshal([]byte(mustJSON(t, ktPayload("kt-rev-1", "Release Record", "h", releaseComponents, nil))), &kt); err != nil {
		t.Fatal(err)
	}
	fields := kt.Fields()
	eq(t, "keys", fields.Keys(), []string{"evidence-url", "release-number"})
	for name, formKey := range map[string]string{"evidence-url": "textfield_b2", "Notes": "textarea_c3", "textarea_c3": "textarea_c3"} {
		f, err := fields.Get(name)
		if err != nil || f.FormKey != formKey {
			t.Fatalf("%s: %+v %v", name, f, err)
		}
	}
	eq(t, "all", len(fields.All()), 3) // the keyless heading is not a field
	_, err := fields.Get("release-id")
	if !errors.Is(err, ErrFieldNotFound) || !strings.Contains(err.Error(), "evidence-url, release-number") {
		t.Fatalf("got %v", err)
	}
}

func TestRecordValuesUseCertHubKeys(t *testing.T) {
	f := newFake(t)
	kt := TopicByID("kt-rev-1")
	_ = json.Unmarshal([]byte(mustJSON(t, ktPayload("kt-rev-1", "R", "h", releaseComponents, nil))), kt)
	f.on("records", "GET", "/records/", []any{recordPayload("r1", "kt-rev-1", "", map[string]any{"textfield_a1": "1.0.0", "textarea_c3": "ok", "orphan_x": 1})})
	recs, err := f.client(t).Records.List(ctx, RecordFilter{TopicID: kt.ID})
	if err != nil {
		t.Fatal(err)
	}
	asJSON(t, "values", recs[0].Values(kt.Fields()), map[string]any{"Notes": "ok", "orphan_x": 1, "release-number": "1.0.0"})
	eq(t, "params", params(f.calls("")[0]), map[string]string{"context__knowledge_unit_topic_id": "kt-rev-1"})
}

func TestRecordsListRefusesAnUnfilteredTenantScan(t *testing.T) {
	f := newFake(t)
	c := f.client(t)
	if _, err := c.Records.List(ctx, RecordFilter{}); err == nil || !strings.Contains(err.Error(), "unfiltered") {
		t.Fatalf("got %v", err)
	}
	if _, err := c.Records.All(ctx, RecordFilter{}); err == nil {
		t.Fatal("All scanned the tenant")
	}
	eq(t, "calls", len(f.calls("")), 0)
}

func TestRecordsListByIDs(t *testing.T) {
	f := newFake(t)
	f.on("records", "GET", "/records/", []any{})
	if _, err := f.client(t).Records.List(ctx, RecordFilter{IDs: []string{"a", "b"}}); err != nil {
		t.Fatal(err)
	}
	eq(t, "params", params(f.calls("")[0]), map[string]string{"id__in": "a,b"})
}

func TestRecordsAllPagesUntilHasMoreIsFalse(t *testing.T) {
	f := newFake(t)
	f.on("records", "GET", "/records/paginated",
		map[string]any{"items": []any{recordPayload("r1", "kt", "", nil), recordPayload("r2", "kt", "", nil)}, "total": 3, "has_more": true},
		map[string]any{"items": []any{recordPayload("r3", "kt", "", nil)}, "total": 3, "has_more": false},
	)
	recs, err := f.client(t).Records.All(ctx, RecordFilter{TopicID: "kt"})
	if err != nil {
		t.Fatal(err)
	}
	var ids, skips []string
	for _, r := range recs {
		ids = append(ids, r.ID)
	}
	for _, c := range f.calls("") {
		skips = append(skips, c.Params.Get("skip"))
	}
	eq(t, "ids", ids, []string{"r1", "r2", "r3"})
	eq(t, "skips", skips, []string{"0", "2"})
}

func echoRecord(id string) func(*http.Request, any) reply {
	return func(_ *http.Request, body any) reply {
		b, _ := body.(map[string]any)
		name, _ := b["name"].(string)
		data, _ := b["data"].(map[string]any)
		return reply{Status: 201, Body: recordPayload(id, "kt-rev-1", name, data)}
	}
}

func TestRecordCreateResolvesContextAndFormKeys(t *testing.T) {
	f := newFake(t)
	f.on("techdoc", "GET", "/kt/kt-rev-1", ktPayload("kt-rev-1", "Release Record", "kt-hist-1", releaseComponents, nil))
	f.on("techdoc", "GET", "/ku/ku-hist-1", kuPayload())
	f.on("records", "POST", "/records/", echoRecord("new-record"))
	rec, err := f.client(t).Records.Create(ctx, TopicByID("kt-rev-1"), RecordInput{
		Name:   "Release 1.0.0",
		Values: map[string]any{"release-number": "1.0.0", "evidence-url": "https://ci/run/1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	asJSON(t, "body", f.calls("records")[0].JSON, map[string]any{
		"context": map[string]any{"knowledge_unit_id": "ku-rev-1", "knowledge_unit_topic_id": "kt-rev-1", "linked_product": "prod-hist-1"},
		"data":    map[string]any{"textfield_a1": "1.0.0", "textfield_b2": "https://ci/run/1"},
		"form":    map[string]any{},
		"name":    "Release 1.0.0",
	})
	// The KU revision is the one the topic belongs to, not just the latest.
	eq(t, "ku params", params(f.calls("techdoc")[1]), map[string]string{"version": "1.0"})
	eq(t, "id", rec.ID, "new-record")
}

func TestRecordCreateWithAnUnknownFieldSendsNothing(t *testing.T) {
	f := newFake(t)
	f.on("techdoc", "GET", "/kt/kt-rev-1", ktPayload("kt-rev-1", "Release Record", "kt-hist-1", releaseComponents, nil))
	_, err := f.client(t).Records.Create(ctx, TopicByID("kt-rev-1"), RecordInput{Name: "x", Values: map[string]any{"release-id": "abc"}})
	if !errors.Is(err, ErrFieldNotFound) {
		t.Fatalf("got %v", err)
	}
	eq(t, "records calls", len(f.calls("records")), 0)
}

func TestRecordUpdateMergesIntoCurrentData(t *testing.T) {
	f := newFake(t)
	f.on("records", "GET", "/records/r1", recordPayload("r1", "kt-rev-1", "", map[string]any{"textfield_a1": "1.0", "textarea_c3": "old"}))
	f.on("techdoc", "GET", "/kt/kt-rev-1", ktPayload("kt-rev-1", "Release Record", "kt-hist-1", releaseComponents, nil))
	f.on("records", "PATCH", "/records/r1", echoRecord("r1"))
	c := f.client(t)
	rec, err := c.Records.Get(ctx, "r1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Records.Update(ctx, rec, RecordInput{Values: map[string]any{"Notes": "new"}}, nil); err != nil {
		t.Fatal(err)
	}
	calls := f.calls("records")
	asJSON(t, "patch", calls[len(calls)-1].JSON, map[string]any{"data": map[string]any{"textarea_c3": "new", "textfield_a1": "1.0"}})
}

func TestRecordDelete(t *testing.T) {
	f := newFake(t)
	f.on("records", "DELETE", "/records/r1", reply{Status: 204})
	if err := f.client(t).Records.Delete(ctx, "r1"); err != nil {
		t.Fatal(err)
	}
	eq(t, "method", f.calls("")[0].Method, "DELETE")
}

func TestAWriteToAnApprovedRecordIsAReadOnlyError(t *testing.T) {
	f := newFake(t)
	f.on("records", "PATCH", "/records/r1", reply{Status: 423, Body: map[string]any{
		"detail": "Record r1 is part of an approved version", "code": "read_only", "reason": "approved",
		"object_type": "record", "object_id": "r1", "request_id": "x",
	}})
	_, err := f.client(t).Records.Update(ctx, &Record{ID: "r1", Data: map[string]any{"a": 1}}, RecordInput{Name: "new"}, nil)
	var e *APIError
	if !errors.Is(err, ErrReadOnly) || !errors.As(err, &e) {
		t.Fatalf("got %v", err)
	}
	eq(t, "read-only", []string{e.ReadOnlyReason(), e.ReadOnlyObjectType(), e.ReadOnlyObjectID()}, []string{"approved", "record", "r1"})
	if !strings.Contains(err.Error(), "approved or locked version") {
		t.Fatalf("message %q", err.Error())
	}
}

func TestTracesListAndLinks(t *testing.T) {
	f := newFake(t)
	f.on("tracer", "GET", "/traces", map[string]any{
		"source_node": map[string]any{"type": "Record", "node_id": "r1"},
		"target_node_map": map[string]any{
			"Record": []any{map[string]any{
				"trace_id": "t1", "relation_type": "connected_within_use_case", "hopsAwayFromSource": 1,
				"node": map[string]any{"type": "Record", "node_id": "r2"},
			}},
			"Document": []any{},
		},
	})
	connected, err := f.client(t).Traces.List(ctx, "r1")
	if err != nil {
		t.Fatal(err)
	}
	links := connected.Links()
	if len(links) != 1 || links[0].Node.NodeID != "r2" || links[0].RelationType != UseCaseRelationType {
		t.Fatalf("links %+v", links)
	}
	eq(t, "params", params(f.calls("")[0]), map[string]string{"node_id": "r1", "node_type": "Record", "version": "", "n_hops": "1"})
}

func TestTracesBatchChunksSequentiallyAndDedupes(t *testing.T) {
	f := newFake(t)
	f.on("tracer", "POST", "/traces/batch/list", func(_ *http.Request, body any) reply {
		results := map[string]any{}
		for _, n := range body.(map[string]any)["nodes"].([]any) {
			id := n.(map[string]any)["node_id"].(string)
			// Tracer keys results "Record:<id>:", not by the id asked for.
			results["Record:"+id+":"] = map[string]any{"source_node": map[string]any{"type": "Record", "node_id": id}, "target_node_map": map[string]any{}}
		}
		return reply{Body: map[string]any{"results": results}}
	})
	ids := make([]string, 0, 150)
	for i := 0; i < 150; i++ {
		ids = append(ids, "r"+strings.Repeat("x", i))
	}
	out, err := f.client(t).Traces.Batch(ctx, append(ids, ids[0], ids[1]))
	if err != nil {
		t.Fatal(err)
	}
	eq(t, "results", len(out), 150)
	if _, ok := out[ids[0]]; !ok {
		t.Fatal("not keyed by record id")
	}
	var sizes []int
	for _, c := range f.calls("") {
		body := c.JSON.(map[string]any)
		sizes = append(sizes, len(body["nodes"].([]any)))
		eq(t, "mode", body["mode"], "legacy_connected_nodes")
	}
	eq(t, "chunks", sizes, []int{100, 50})
}

func TestTraceCreatePlain(t *testing.T) {
	f := newFake(t)
	f.on("tracer", "POST", "/trace", tracePayload("a", "b", "is_related"))
	trace, err := f.client(t).Traces.Create(ctx, TraceInput{Source: "a", Target: "b", Bidirectional: true})
	if err != nil {
		t.Fatal(err)
	}
	eq(t, "trace id", trace.TraceID, "trace-1")
	asJSON(t, "body", f.calls("")[0].JSON, map[string]any{
		"backward_relation_type": "is_related", "create_bidirectional": true, "origin": "manual",
		"relation_type": "is_related", "source": "a", "sourceType": "Record", "sourceVersion": "",
		"target": "b", "targetType": "Record", "targetVersion": "",
	})
}

func TestGlobalElementsListFindAndRecordsByCertHubKey(t *testing.T) {
	element := map[string]any{
		"_id": "ge-1", "name": "Intended Use", "type": "product_data_collection",
		"schema":   map[string]any{"components": []any{map[string]any{"label": "Statement", "key": "textarea_x1", "type": "textarea", "properties": map[string]any{"certhub-key": "statement"}}}},
		"metadata": map[string]any{}, "audit_info": map[string]any{},
	}
	users := map[string]any{"_id": "ge-2", "name": "Users", "schema": map[string]any{}}
	f := newFake(t)
	f.on("records", "GET", "/global-elements/", []any{element, users})
	f.on("records", "GET", "/records/", []any{recordPayload("r1", "", "", map[string]any{"textarea_x1": "Sterilises instruments"})})
	c := f.client(t)
	ge, err := c.GlobalElements.Find(ctx, "intended  use", "")
	if err != nil {
		t.Fatal(err)
	}
	eq(t, "id", ge.ID, "ge-1")
	eq(t, "keys", ge.Fields().Keys(), []string{"statement"})
	recs, err := c.GlobalElements.Records(ctx, ge.ID)
	if err != nil {
		t.Fatal(err)
	}
	asJSON(t, "values", recs[0].Values(ge.Fields()), map[string]any{"statement": "Sterilises instruments"})
	eq(t, "records params", params(f.calls("records")[1]), map[string]string{"context__global_element_id": "ge-1"})
	if _, err := c.GlobalElements.List(ctx, "product_data_collection"); err != nil {
		t.Fatal(err)
	}
	calls := f.calls("records")
	eq(t, "type param", params(calls[len(calls)-1]), map[string]string{"type": "product_data_collection"})
	if _, err := c.GlobalElements.Find(ctx, "nope", ""); !errors.Is(err, ErrGlobalElementNotFound) {
		t.Fatalf("got %v", err)
	}
}

func TestRecordsFilterByNameOnlyOnThePagedEndpoint(t *testing.T) {
	f := newFake(t)
	f.on("records", "GET", "/records/paginated", map[string]any{"items": []any{}, "total": 0, "has_more": false})
	c := f.client(t)
	if _, err := c.Records.All(ctx, RecordFilter{TopicID: "kt", NameContains: "sdk-it-"}); err != nil {
		t.Fatal(err)
	}
	eq(t, "params", params(f.calls("")[0]), map[string]string{"context__knowledge_unit_topic_id": "kt", "name": "sdk-it-", "skip": "0", "limit": "200"})
	if _, err := c.Records.List(ctx, RecordFilter{TopicID: "kt", NameContains: "x"}); err == nil {
		t.Fatal("List accepted a name filter it cannot send")
	}
}
