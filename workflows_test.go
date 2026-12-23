package certhub

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
)

// --- snapshot -------------------------------------------------------------------------

const product = "prod-hist-1"

const ur, sr, ver = "ur-hist", "sr-hist", "ver-hist"

var srColumns = []any{
	map[string]any{"relation_name": "Derived from User Requirement", "target_knowledge_topic_name": "User Requirements", "target_knowledge_topic_history_id": ur, "bidirection": true},
	map[string]any{"relation_name": "Verified By", "target_knowledge_topic_name": "Verification", "target_knowledge_topic_history_id": ver, "bidirection": true},
}

var urColumns = []any{
	map[string]any{"relation_name": "Leads to", "target_knowledge_topic_name": "System Requirements", "target_knowledge_topic_history_id": sr, "bidirection": true},
}

func components(prefix string) []any {
	return []any{
		map[string]any{"label": "ID", "key": "textfield_" + prefix + "id", "type": "textfield", "properties": map[string]any{"certhub-key": "req-id"}},
		map[string]any{"label": "Description", "key": "textarea_" + prefix + "d", "type": "textarea", "properties": map[string]any{}},
	}
}

func topic(rev, name, history string, columns []any) map[string]any {
	return ktPayload(rev, name, history, components(rev[:2]), columns)
}

func rec(id, kt, reqID string) map[string]any {
	return recordPayload(id, kt, reqID+" name", map[string]any{"textfield_" + kt[:2] + "id": reqID, "other": 1})
}

func node(id, nodeType string) map[string]any {
	return map[string]any{"type": nodeType, "node_id": id, "tenant_metadata": map[string]any{}, "audit_info": map[string]any{}}
}

type edge struct{ target, nodeType, relation string }

func connected(source string, targets []edge) map[string]any {
	byType := map[string]any{}
	for _, e := range targets {
		list, _ := byType[e.nodeType].([]any)
		byType[e.nodeType] = append(list, map[string]any{
			"trace_id": "t-" + source + "-" + e.target, "node": node(e.target, e.nodeType), "relation_type": e.relation,
		})
	}
	return map[string]any{"source_node": node(source, "Record"), "target_node_map": byType}
}

func batchAnswer(results func(id string) (string, map[string]any)) func(*http.Request, any) reply {
	return func(_ *http.Request, body any) reply {
		out := map[string]any{}
		for _, n := range body.(map[string]any)["nodes"].([]any) {
			key, value := results(n.(map[string]any)["node_id"].(string))
			out[key] = value
		}
		return reply{Body: map[string]any{"results": out}}
	}
}

func productFake(t *testing.T) *fakeCertHub {
	f := newFake(t)
	f.on("techdoc", "GET", "/products/"+product, map[string]any{
		"_id": "prod-rev-7", "name": "Sterilisator 20A", "product_history_id": product, "major_version": 1, "minor_version": 2,
		"knowledge_units": []any{map[string]any{
			"id": "ku-rev-1", "knowledge_unit_name": "Requirements", "knowledge_unit_history_id": "ku-hist-1",
			"knowledge_topics": []any{
				topic("ur-rev", "User Requirements", ur, nil),
				topic("sr-rev", "System Requirements", sr, nil),
				topic("ve-rev", "Verification", ver, nil),
				topic("ha-rev", "Hazards", "haz-hist", nil),
			},
		}},
	})
	f.on("techdoc", "GET", "/kt/ur-rev", topic("ur-rev", "User Requirements", ur, urColumns))
	f.on("techdoc", "GET", "/kt/sr-rev", topic("sr-rev", "System Requirements", sr, srColumns))
	f.on("techdoc", "GET", "/kt/ve-rev", topic("ve-rev", "Verification", ver, []any{}))
	pages := map[string][]any{
		"ur-rev": {rec("ur1", "ur-rev", "UR-1")},
		"sr-rev": {rec("sr1", "sr-rev", "SR-1"), rec("sr2", "sr-rev", "SR-2")},
		"ve-rev": {rec("ve1", "ve-rev", "VER-1")},
	}
	f.on("records", "GET", "/records/paginated", func(r *http.Request, _ any) reply {
		items := pages[r.URL.Query().Get("context__knowledge_unit_topic_id")]
		return reply{Body: map[string]any{"items": items, "total": len(items), "has_more": false}}
	})
	// UR-1 <-> SR-1 and SR-1 <-> VER-1 (use case), SR-2 has none, and SR-1 mentions a
	// document outside the snapshot.
	use := UseCaseRelationType
	graph := map[string][]edge{
		"ur1": {{"sr1", "Record", use}},
		"sr1": {{"ur1", "Record", use}, {"ve1", "Record", use}, {"doc9", "Document", "mentions"}},
		"sr2": {},
		"ve1": {{"sr1", "Record", use}},
	}
	f.on("tracer", "POST", "/traces/batch/list", batchAnswer(func(id string) (string, map[string]any) {
		return id, connected(id, graph[id])
	}))
	return f
}

func ids(items []*Item) []string {
	out := []string{}
	for _, i := range items {
		out = append(out, i.ID())
	}
	return out
}

func TestSnapshotJoinsTopicsRecordsAndNamedTraces(t *testing.T) {
	f := productFake(t)
	snap, err := f.client(t).Snapshot(ctx, product, &SnapshotOptions{
		Topics: []string{"User Requirements", "system requirements", ver}, Version: "1.2",
	})
	if err != nil {
		t.Fatal(err)
	}
	eq(t, "version", snap.Version(), "1.2")
	var names []string
	for _, topic := range snap.Topics {
		names = append(names, topic.Name())
	}
	eq(t, "topics", names, []string{"User Requirements", "System Requirements", "Verification"})
	srs, _ := snap.Topic("System Requirements")
	sr1, err := srs.Get("SR-1", "req-id")
	if err != nil {
		t.Fatal(err)
	}
	asJSON(t, "values", sr1.Values, map[string]any{"other": 1, "req-id": "SR-1"})

	// Relation names come from each side's own use case, by topic history ID.
	eq(t, "verified by", ids(sr1.Linked("Verified By", "")), []string{"ve1"})
	eq(t, "derived from", ids(sr1.Linked("Derived from User Requirement", "")), []string{"ur1"})
	eq(t, "leads to", ids(snap.Item("ur1").Linked("Leads to", "")), []string{"sr1"})
	// A trace to something outside the snapshot is kept, with no target item.
	var doc *TraceLink
	for _, l := range sr1.Links {
		if l.TargetID == "doc9" {
			doc = l
		}
	}
	if doc == nil || doc.Target != nil || doc.TargetType != "Document" || doc.Relation != "" || doc.InUseCase() {
		t.Fatalf("doc link %+v", doc)
	}

	cov, err := snap.Coverage("System Requirements", "Verification", "")
	if err != nil {
		t.Fatal(err)
	}
	eq(t, "covered", ids(cov.Covered), []string{"sr1"})
	eq(t, "uncovered", ids(cov.Uncovered), []string{"sr2"})
	eq(t, "coverage", cov.String(), "System Requirements -> Verification: 1/2 covered")
	rows, _ := snap.Matrix("System Requirements", "Verification")
	eq(t, "matrix", [][]string{{rows[0].Item.ID(), strings.Join(ids(rows[0].Linked), ",")}, {rows[1].Item.ID(), strings.Join(ids(rows[1].Linked), ",")}},
		[][]string{{"sr1", "ve1"}, {"sr2", ""}})

	var exported map[string]any
	b, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	_ = json.Unmarshal(b, &exported)
	eq(t, "export version", exported["product"].(map[string]any)["version"], "1.2")
	asJSON(t, "export relation", exported["topics"].([]any)[1].(map[string]any)["relations"].([]any)[1],
		map[string]any{"name": "Verified By", "target_topic": "Verification"})

	// One product call (pinned), one use-case call per topic, one batch for all records.
	techdoc := f.calls("techdoc")
	eq(t, "pinned", params(techdoc[0]), map[string]string{"version": "1.2"})
	eq(t, "techdoc calls", len(techdoc), 4)
	for _, c := range techdoc[1:] {
		eq(t, "use case config", params(c), map[string]string{"include_use_case_config": "true"})
	}
	tracer := f.calls("tracer")
	eq(t, "tracer calls", len(tracer), 1)
	var sentIDs []string
	for _, n := range tracer[0].JSON.(map[string]any)["nodes"].([]any) {
		sentIDs = append(sentIDs, n.(map[string]any)["node_id"].(string))
	}
	eq(t, "batch ids", sentIDs, []string{"ur1", "sr1", "sr2", "ve1"})
}

func TestSnapshotWithoutTracesSkipsTracerAndUseCases(t *testing.T) {
	f := productFake(t)
	snap, err := f.client(t).Snapshot(ctx, product, &SnapshotOptions{Topics: []string{"Verification"}, SkipTraces: true})
	if err != nil {
		t.Fatal(err)
	}
	eq(t, "items", len(snap.Topics[0].Items), 1)
	eq(t, "tracer", len(f.calls("tracer")), 0)
	eq(t, "techdoc", len(f.calls("techdoc")), 1)
}

func TestSnapshotNamesTheTopicsItKnowsWhenOneIsMissing(t *testing.T) {
	f := productFake(t)
	c := f.client(t)
	_, err := c.Snapshot(ctx, product, &SnapshotOptions{Topics: []string{"Risk Controls"}})
	if !errors.Is(err, ErrTopicNotFound) || !strings.Contains(err.Error(), "Risk Controls") || !strings.Contains(err.Error(), "Hazards") {
		t.Fatalf("got %v", err)
	}
	snap, _ := c.Snapshot(ctx, product, &SnapshotOptions{Topics: []string{"Verification"}, SkipTraces: true})
	if _, err := snap.Topic("Hazards"); !errors.Is(err, ErrTopicNotFound) || !strings.Contains(err.Error(), "not in this snapshot") {
		t.Fatalf("got %v", err)
	}
}

func TestSnapshotCanIncludeFamilyTopicsAndLatestApproved(t *testing.T) {
	f := productFake(t)
	c := f.client(t)
	_, _ = c.Snapshot(ctx, product, &SnapshotOptions{Topics: []string{"Verification"}, SkipTraces: true, LatestApproved: true})
	eq(t, "latest approved", params(f.calls("techdoc")[0]), map[string]string{"latest_approved": "true"})
	_, _ = c.Snapshot(ctx, product, &SnapshotOptions{Topics: []string{"Verification"}, SkipTraces: true, IncludeFamilies: true})
	calls := f.calls("techdoc")
	eq(t, "families", params(calls[len(calls)-1]), map[string]string{"combine_related_product_families_kus": "true"})
}

func TestSnapshotStopsAtTheFirstFailingTopic(t *testing.T) {
	f := productFake(t)
	f.on("records", "GET", "/records/paginated", reply{Status: 403, Body: map[string]any{"detail": "no"}})
	_, err := f.client(t).Snapshot(ctx, product, &SnapshotOptions{Topics: []string{"Verification"}})
	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("got %v", err)
	}
	eq(t, "tracer", len(f.calls("tracer")), 0)
}

func TestTracesInTheEdgesShapeAreJoinedToo(t *testing.T) {
	// Tracer's edges carry endpoints keyed node_id although the schema says {id, collection}.
	f := productFake(t)
	f.on("tracer", "POST", "/traces/batch/list", batchAnswer(func(id string) (string, map[string]any) {
		out := connected(id, nil)
		out["edges"] = []any{}
		if id == "sr2" {
			out["edges"] = []any{map[string]any{
				"_id": "e1", "source_node": map[string]any{"node_id": "sr2", "type": "Record"},
				"target_node": map[string]any{"node_id": "ve1", "type": "Record"}, "relation_type": []any{UseCaseRelationType},
			}}
		}
		return id, out
	}))
	snap, err := f.client(t).Snapshot(ctx, product, &SnapshotOptions{Topics: []string{"System Requirements", "Verification"}})
	if err != nil {
		t.Fatal(err)
	}
	eq(t, "linked", ids(snap.Item("sr2").Linked("Verified By", "")), []string{"ve1"})
}

func TestTracerWireFormatFromCadence(t *testing.T) {
	// What Tracer really sends: results keyed "Record:<id>:", legacy mode fills only
	// edges, endpoints keyed node_id. The links must still join.
	f := productFake(t)
	edges := map[string][][2]string{"sr1": {{"sr1", "ve1"}}, "ve1": {{"sr1", "ve1"}}}
	f.on("tracer", "POST", "/traces/batch/list", batchAnswer(func(id string) (string, map[string]any) {
		list := []any{}
		for _, e := range edges[id] {
			list = append(list, map[string]any{
				"_id": e[0] + "-" + e[1], "source": "Record:" + e[0] + ":", "target": "Record:" + e[1] + ":",
				"relation_type": []any{UseCaseRelationType}, "source_node": node(e[0], "Record"), "target_node": node(e[1], "Record"),
			})
		}
		return "Record:" + id + ":", map[string]any{"source_node": node(id, "Record"), "target_node_map": map[string]any{}, "edges": list}
	}))
	c := f.client(t)
	batch, err := c.Traces.Batch(ctx, []string{"sr1", "ve1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := batch["sr1"]; !ok || len(batch) != 2 {
		t.Fatalf("batch keys %v", batch)
	}
	snap, err := c.Snapshot(ctx, product, &SnapshotOptions{Topics: []string{"System Requirements", "Verification"}})
	if err != nil {
		t.Fatal(err)
	}
	eq(t, "sr1", ids(snap.Item("sr1").Linked("Verified By", "")), []string{"ve1"})
	eq(t, "ve1", ids(snap.Item("ve1").Linked("", "System Requirements")), []string{"sr1"})
	cov, _ := snap.Coverage("System Requirements", "Verification", "")
	eq(t, "uncovered", ids(cov.Uncovered), []string{"sr2"})
}

func TestLinksStoredAsIsRelatedAreNamedByTheUseCaseToo(t *testing.T) {
	// Real dev data links use-case topics with is_related; the use case still names them.
	f := productFake(t)
	graph := map[string][]edge{"sr1": {{"ve1", "Record", "is_related"}}, "ve1": {{"sr1", "Record", "is_related"}}}
	f.on("tracer", "POST", "/traces/batch/list", batchAnswer(func(id string) (string, map[string]any) {
		return id, connected(id, graph[id])
	}))
	snap, err := f.client(t).Snapshot(ctx, product, &SnapshotOptions{Topics: []string{"System Requirements", "Verification"}})
	if err != nil {
		t.Fatal(err)
	}
	links := snap.Item("sr1").Links
	if len(links) != 1 || links[0].Relation != "Verified By" || links[0].RelationType != "is_related" || links[0].InUseCase() {
		t.Fatalf("links %+v", links)
	}
}

func TestResolveATopicAtAProductVersion(t *testing.T) {
	f := productFake(t)
	c := f.client(t)
	kt, err := c.KnowledgeTopics.Resolve(ctx, product, sr, &ProductOptions{Version: "1.2"})
	if err != nil {
		t.Fatal(err)
	}
	eq(t, "topic", []string{kt.ID, kt.Name}, []string{"sr-rev", "System Requirements"})
	calls := f.calls("techdoc")
	eq(t, "pinned", params(calls[len(calls)-1]), map[string]string{"version": "1.2"})
	if _, err := c.KnowledgeTopics.Resolve(ctx, product, "nope", nil); !errors.Is(err, ErrTopicNotFound) {
		t.Fatalf("got %v", err)
	}
}

// --- upsert --------------------------------------------------------------------------

var release = []any{
	map[string]any{"label": "Release", "key": "textfield_rel", "type": "textfield", "properties": map[string]any{"certhub-key": "release-number"}},
	map[string]any{"label": "URL", "key": "textfield_url", "type": "textfield", "properties": map[string]any{"certhub-key": "evidence-url"}},
}

func releaseFake(t *testing.T, existing ...any) *fakeCertHub {
	f := newFake(t)
	f.on("techdoc", "GET", "/kt/rel-rev", ktPayload("rel-rev", "Release Record", "kt-hist-1", release, nil))
	f.on("techdoc", "GET", "/ku/ku-hist-1", map[string]any{"id": "ku-rev-1", "knowledge_unit_name": "KU", "knowledge_unit_history_id": "ku-hist-1"})
	f.on("records", "POST", "/records/", echoRecord("new"))
	f.on("records", "PATCH", "/records/r1", echoRecord("r1"))
	f.on("records", "GET", "/records/paginated", map[string]any{"items": nonNil(existing), "total": len(existing), "has_more": false})
	return f
}

func methods(calls []sent) []string {
	var out []string
	for _, c := range calls {
		out = append(out, c.Method)
	}
	return out
}

func TestUpsertCreatesWhenNothingMatches(t *testing.T) {
	f := releaseFake(t, recordPayload("r0", "rel-rev", "", map[string]any{"textfield_rel": "1.3.0"}))
	res, err := f.client(t).Records.Upsert(ctx, TopicByID("rel-rev"), map[string]any{"release-number": "1.4.0"},
		RecordInput{Name: "Release 1.4.0", Values: map[string]any{"evidence-url": "u"}})
	if err != nil {
		t.Fatal(err)
	}
	eq(t, "action", res.Action, Created)
	calls := f.calls("records")
	asJSON(t, "data", calls[len(calls)-1].JSON.(map[string]any)["data"], map[string]any{"textfield_rel": "1.4.0", "textfield_url": "u"})
}

func TestUpsertLeavesAnIdenticalRecordAlone(t *testing.T) {
	f := releaseFake(t, recordPayload("r1", "rel-rev", "Release 1.4.0", map[string]any{"textfield_rel": "1.4.0", "textfield_url": "u"}))
	res, err := f.client(t).Records.Upsert(ctx, TopicByID("rel-rev"), map[string]any{"release-number": "1.4.0"},
		RecordInput{Name: "Release 1.4.0", Values: map[string]any{"evidence-url": "u"}})
	if err != nil {
		t.Fatal(err)
	}
	eq(t, "action", res.Action, Unchanged)
	eq(t, "nothing written", methods(f.calls("records")), []string{"GET"})
}

func TestUpsertComparesNumbersByValue(t *testing.T) {
	// A decoded record holds 3 as float64; the caller passes an int. Still unchanged.
	f := releaseFake(t, recordPayload("r1", "rel-rev", "R", map[string]any{"textfield_rel": 3, "textfield_url": "u"}))
	res, err := f.client(t).Records.Upsert(ctx, TopicByID("rel-rev"), map[string]any{"release-number": 3},
		RecordInput{Name: "R", Values: map[string]any{"evidence-url": "u"}})
	if err != nil {
		t.Fatal(err)
	}
	eq(t, "action", res.Action, Unchanged)
}

func TestUpsertUpdatesAChangedRecord(t *testing.T) {
	f := releaseFake(t, recordPayload("r1", "rel-rev", "Release 1.4.0", map[string]any{"textfield_rel": "1.4.0", "textfield_url": "old", "keep": 1}))
	res, err := f.client(t).Records.Upsert(ctx, TopicByID("rel-rev"), map[string]any{"release-number": "1.4.0"},
		RecordInput{Name: "Release 1.4.0", Values: map[string]any{"evidence-url": "new"}})
	if err != nil {
		t.Fatal(err)
	}
	eq(t, "action", res.Action, Updated)
	calls := f.calls("records")
	patch := calls[len(calls)-1]
	eq(t, "method", patch.Method, "PATCH")
	asJSON(t, "data", patch.JSON.(map[string]any)["data"], map[string]any{"keep": 1, "textfield_rel": "1.4.0", "textfield_url": "new"})
}

func TestUpsertNeverGuessesBetweenDuplicates(t *testing.T) {
	f := releaseFake(t,
		recordPayload("r1", "rel-rev", "", map[string]any{"textfield_rel": "1.4.0"}),
		recordPayload("r2", "rel-rev", "", map[string]any{"textfield_rel": "1.4.0"}))
	_, err := f.client(t).Records.Upsert(ctx, TopicByID("rel-rev"), map[string]any{"release-number": "1.4.0"}, RecordInput{Name: "x"})
	var dup *DuplicateRecordsError
	if !errors.As(err, &dup) || !errors.Is(err, ErrDuplicateRecords) || len(dup.Records) != 2 || !strings.Contains(err.Error(), "r1, r2") {
		t.Fatalf("got %v", err)
	}
	eq(t, "nothing written", methods(f.calls("records")), []string{"GET"})
}

func TestUpsertNeedsAMatch(t *testing.T) {
	f := releaseFake(t)
	if _, err := f.client(t).Records.Upsert(ctx, TopicByID("rel-rev"), nil, RecordInput{Name: "x"}); err == nil {
		t.Fatal("no error")
	}
	eq(t, "calls", len(f.calls("")), 0)
}

func TestPrepareIsCreateWithoutSending(t *testing.T) {
	f := releaseFake(t)
	body, err := f.client(t).Records.Prepare(ctx, TopicByID("rel-rev"), RecordInput{Name: "Release 1.4.0", Values: map[string]any{"release-number": "1.4.0"}})
	if err != nil {
		t.Fatal(err)
	}
	asJSON(t, "body", body, map[string]any{
		"context": map[string]any{"knowledge_unit_id": "ku-rev-1", "knowledge_unit_topic_id": "rel-rev", "linked_product": "prod-hist-1"},
		"data":    map[string]any{"textfield_rel": "1.4.0"},
		"form":    map[string]any{},
		"name":    "Release 1.4.0",
	})
	eq(t, "records calls", len(f.calls("records")), 0)
}

// --- connect -------------------------------------------------------------------------

var sysreqColumns = []any{
	map[string]any{"relation_name": "Verified By", "target_knowledge_topic_name": "Verification", "target_knowledge_topic_history_id": "verif-hist", "bidirection": true},
	map[string]any{"relation_name": "Refines", "target_knowledge_topic_name": "System Requirements", "target_knowledge_topic_history_id": "sysreq-hist", "bidirection": false},
}

func useCaseFake(t *testing.T) *fakeCertHub {
	f := newFake(t)
	f.on("records", "GET", "/records/req-1", recordPayload("req-1", "sysreq-rev", "", nil))
	f.on("records", "GET", "/records/req-2", recordPayload("req-2", "sysreq-rev", "", nil))
	f.on("records", "GET", "/records/ver-1", recordPayload("ver-1", "verif-rev", "", nil))
	f.on("techdoc", "GET", "/kt/sysreq-rev", ktPayload("sysreq-rev", "System Requirements", "sysreq-hist", nil, sysreqColumns))
	f.on("techdoc", "GET", "/kt/verif-rev", ktPayload("verif-rev", "Verification", "verif-hist", nil, nil))
	f.on("tracer", "POST", "/trace", func(_ *http.Request, body any) reply {
		b := body.(map[string]any)
		return reply{Body: tracePayload(b["source"].(string), b["target"].(string), b["relation_type"].(string))}
	})
	return f
}

func TestConnectAcrossTopicsIsBidirectionalLikeTheDashboard(t *testing.T) {
	f := useCaseFake(t)
	conn, err := f.client(t).Connect(ctx, "req-1", "ver-1", "")
	if err != nil {
		t.Fatal(err)
	}
	eq(t, "relation", conn.Relation.RelationName, "Verified By")
	eq(t, "relation type", conn.Trace.RelationType, UseCaseRelationType)
	// Exactly the payload the Frontend's use-case columns send (use-save-use-case-traces.ts).
	asJSON(t, "body", f.calls("tracer")[0].JSON, map[string]any{
		"backward_relation_type": UseCaseRelationType, "create_bidirectional": true, "manual_source": "use_case",
		"origin": "manual", "relation_type": UseCaseRelationType, "source": "req-1", "sourceType": "Record",
		"sourceVersion": "", "target": "ver-1", "targetType": "Record", "targetVersion": "",
	})
	// The source topic is loaded with its use-case config, the target's only for its history id.
	techdoc := f.calls("techdoc")
	eq(t, "source params", params(techdoc[0]), map[string]string{"include_use_case_config": "true"})
	eq(t, "target params", params(techdoc[1]), map[string]string{})
}

func TestConnectWithinOneTopicIsOneWay(t *testing.T) {
	f := useCaseFake(t)
	if _, err := f.client(t).Connect(ctx, "req-1", "req-2", ""); err != nil {
		t.Fatal(err)
	}
	body := f.calls("tracer")[0].JSON.(map[string]any)
	eq(t, "bidirectional", body["create_bidirectional"], false)
	if _, ok := body["backward_relation_type"]; ok {
		t.Fatal("backward_relation_type sent for a one-way trace")
	}
	// Same topic: the target topic is not fetched a second time.
	eq(t, "techdoc calls", len(f.calls("techdoc")), 1)
}

func TestConnectRefusesTopicsTheUseCaseDoesNotLink(t *testing.T) {
	f := useCaseFake(t)
	f.on("records", "GET", "/records/doc-1", recordPayload("doc-1", "other-rev", "", nil))
	f.on("techdoc", "GET", "/kt/other-rev", ktPayload("other-rev", "Hazards", "haz-hist", nil, nil))
	_, err := f.client(t).Connect(ctx, "req-1", "doc-1", "")
	if !errors.Is(err, ErrConnectionNotAllowed) || !strings.Contains(err.Error(), "Verified By -> Verification") {
		t.Fatalf("got %v", err)
	}
	eq(t, "tracer calls", len(f.calls("tracer")), 0)
}

func TestConnectWithAWrongRelationName(t *testing.T) {
	f := useCaseFake(t)
	_, err := f.client(t).Connect(ctx, "req-1", "ver-1", "Implemented By")
	if !errors.Is(err, ErrConnectionNotAllowed) || !strings.Contains(err.Error(), `"Verified By"`) {
		t.Fatalf("got %v", err)
	}
}

func TestConnectAsksForRelationWhenSeveralFit(t *testing.T) {
	f := useCaseFake(t)
	columns := append(append([]any{}, sysreqColumns...), map[string]any{
		"relation_name": "Validated By", "target_knowledge_topic_name": "Verification", "target_knowledge_topic_history_id": "verif-hist", "bidirection": true,
	})
	f.on("techdoc", "GET", "/kt/sysreq-rev", ktPayload("sysreq-rev", "System Requirements", "sysreq-hist", nil, columns))
	c := f.client(t)
	_, err := c.Connect(ctx, "req-1", "ver-1", "")
	if !errors.Is(err, ErrAmbiguousRelation) || !strings.Contains(err.Error(), `"Verified By", "Validated By"`) {
		t.Fatalf("got %v", err)
	}
	conn, err := c.Connect(ctx, "req-1", "ver-1", "validated by")
	if err != nil {
		t.Fatal(err)
	}
	eq(t, "relation", conn.Relation.RelationName, "Validated By")
}

// --- QMS base path --------------------------------------------------------------------

func TestQMSCallsKeepTheTenantBasePath(t *testing.T) {
	// The generated builders resolve paths relative to the base URL; without a trailing
	// slash they dropped /client/<tenant>.
	f := newFake(t)
	f.on("qms", "GET", "/client/t-42/api/sop/", []any{})
	urls := f.baseURLs()
	urls["qms"] = f.server.URL + "/qms/client/t-42"
	c, err := New(Options{APIKey: "k", BaseURLs: urls})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.API.QMS.ListSopsWithResponse(ctx, nil); err != nil {
		t.Fatal(err)
	}
	eq(t, "path", f.calls("qms")[0].Path, "/client/t-42/api/sop/")
}
