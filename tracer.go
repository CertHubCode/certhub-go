package certhub

import (
	"context"
	"net/http"

	"github.com/CertHubCode/certhub-go/api/tracer"
)

// UseCaseRelationType is the one edge type every use-case connection is stored as;
// relation names ("Verified By") are display-only.
const UseCaseRelationType = "connected_within_use_case"

// Traces reads and creates traces (links) between records and other objects (Tracer).
type Traces struct{ t *transport }

// List is the traces of one record (GET /traces).
func (tr *Traces) List(ctx context.Context, recordID string) (*ConnectedNodes, error) {
	return tr.ListNode(ctx, recordID, "Record", "", 1)
}

// ListNode is the traces of any node, nHops away.
func (tr *Traces) ListNode(ctx context.Context, nodeID, nodeType, version string, nHops int) (*ConnectedNodes, error) {
	params := &tracer.GetNodeLinksParams{NodeID: nodeID, NodeType: tracer.NodeType(nodeType), Version: version, NHops: &nHops}
	var out ConnectedNodes
	err := tr.t.call(ctx, "tracer", func(s string) (*http.Request, error) {
		return tracer.NewGetNodeLinksRequest(s, params)
	}, &out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// batchChunk is how many nodes one POST /traces/batch/list carries.
const batchChunk = 100

// Batch is the traces of many records, keyed by record id (POST /traces/batch/list).
//
// Sent in chunks one after the other, never in parallel: the docs ask integrations not to
// flood the batch endpoint.
func (tr *Traces) Batch(ctx context.Context, recordIDs []string) (map[string]*ConnectedNodes, error) {
	seen := map[string]bool{}
	var ids []string
	for _, id := range recordIDs {
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	out := map[string]*ConnectedNodes{}
	for start := 0; start < len(ids); start += batchChunk {
		chunk := ids[start:min(start+batchChunk, len(ids))]
		nodes := make([]map[string]any, len(chunk))
		for i, id := range chunk {
			nodes[i] = map[string]any{"node_id": id, "node_type": "Record", "version": ""}
		}
		payload := map[string]any{"nodes": nodes, "n_hops": 1, "mode": "legacy_connected_nodes"}
		var body struct {
			Results map[string]*ConnectedNodes `json:"results"`
		}
		err := tr.t.call(ctx, "tracer", func(s string) (*http.Request, error) {
			r, err := jsonBody(payload)
			if err != nil {
				return nil, err
			}
			return tracer.NewBatchRetrieveTracesRequestWithBody(s, "application/json", r)
		}, &body)
		if err != nil {
			return nil, err
		}
		for key, result := range body.Results {
			if result == nil {
				continue
			}
			// Tracer keys results "Record:<id>:" (type:id:version), not by the id it was
			// asked for: key by the node's own id, so callers can look them up.
			if result.SourceNode.NodeID != "" {
				key = result.SourceNode.NodeID
			}
			out[key] = result
		}
	}
	return out, nil
}

// TraceInput describes a trace to create.
type TraceInput struct {
	Source, Target string
	// RelationType is "is_related" when empty. For a use-case connection use Client.Connect.
	RelationType string
	// Bidirectional also creates the backward edge (BackwardRelationType, else RelationType).
	Bidirectional        bool
	BackwardRelationType string
	// SourceType and TargetType are "Record" when empty.
	SourceType, TargetType       string
	SourceVersion, TargetVersion string
	// ManualSource says which dashboard feature made it ("use_case" for use-case columns).
	ManualSource string
}

// Create creates a trace (POST /trace). POST is never retried.
func (tr *Traces) Create(ctx context.Context, in TraceInput) (*Trace, error) {
	payload := map[string]any{
		"source":               in.Source,
		"sourceType":           firstNonEmpty(in.SourceType, "Record"),
		"sourceVersion":        in.SourceVersion,
		"target":               in.Target,
		"targetType":           firstNonEmpty(in.TargetType, "Record"),
		"targetVersion":        in.TargetVersion,
		"relation_type":        firstNonEmpty(in.RelationType, "is_related"),
		"create_bidirectional": in.Bidirectional,
		"origin":               "manual",
	}
	if in.Bidirectional {
		payload["backward_relation_type"] = firstNonEmpty(in.BackwardRelationType, in.RelationType, "is_related")
	}
	if in.ManualSource != "" {
		payload["manual_source"] = in.ManualSource
	}
	var out Trace
	err := tr.t.call(ctx, "tracer", func(s string) (*http.Request, error) {
		r, err := jsonBody(payload)
		if err != nil {
			return nil, err
		}
		return tracer.NewCreateLinkRequestWithBody(s, "application/json", r)
	}, &out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}
