package certhub

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
)

// The hand-written models name the fields an integration needs. Each keeps the whole
// object as received in Raw, so a field the server adds is never lost; read it with
// json.Unmarshal(x.Raw, &yours). The generated models (api/<service>) are the strict,
// complete ones.

// UseCaseRelation is one use-case column of a knowledge topic: which topic its records may connect to.
type UseCaseRelation struct {
	RelationName                  string  `json:"relation_name"`
	TargetKnowledgeTopicName      string  `json:"target_knowledge_topic_name"`
	TargetKnowledgeTopicHistoryID string  `json:"target_knowledge_topic_history_id"`
	Bidirection                   bool    `json:"bidirection"`
	AllowMultiple                 bool    `json:"allow_multiple"`
	Description                   *string `json:"description"`
}

// KnowledgeTopic is one revision of a knowledge topic (KT). ID is the revision ID the Records API wants.
type KnowledgeTopic struct {
	ID                      string          `json:"_id"`
	Name                    string          `json:"knowledge_topic_name"`
	Type                    string          `json:"type"`
	KnowledgeTopicHistoryID string          `json:"knowledge_topic_history_id"`
	ProductHistoryID        string          `json:"product_history_id"`
	KnowledgeUnitHistoryID  string          `json:"knowledge_unit_history_id"`
	KnowledgeUnitVersion    string          `json:"knowledge_unit_version"`
	Schema                  map[string]any  `json:"knowledge_topic_schema"`
	LatestRevisionID        string          `json:"latest_revision_id"`
	UseCaseConfig           map[string]any  `json:"use_case_config"`
	Raw                     json.RawMessage `json:"-"`

	fieldsOnce sync.Once
	fields     *FieldMap
}

func (kt *KnowledgeTopic) UnmarshalJSON(b []byte) error {
	type plain KnowledgeTopic
	var p struct {
		plain
		// knowledge_unit_version arrives as a string; older documents carry a number.
		KnowledgeUnitVersion any `json:"knowledge_unit_version"`
	}
	if err := json.Unmarshal(b, &p); err != nil {
		return err
	}
	kt.ID, kt.Name, kt.Type = p.ID, p.Name, p.Type
	kt.KnowledgeTopicHistoryID, kt.ProductHistoryID = p.KnowledgeTopicHistoryID, p.ProductHistoryID
	kt.KnowledgeUnitHistoryID, kt.Schema = p.KnowledgeUnitHistoryID, p.Schema
	kt.LatestRevisionID, kt.UseCaseConfig = p.LatestRevisionID, p.UseCaseConfig
	kt.KnowledgeUnitVersion = scalarString(p.KnowledgeUnitVersion)
	kt.Raw = append(json.RawMessage(nil), b...)
	return nil
}

// Fields are the form's fields, addressable by certhub-key.
func (kt *KnowledgeTopic) Fields() *FieldMap {
	kt.fieldsOnce.Do(func() { kt.fields = NewFieldMap(kt.Schema) })
	return kt.fields
}

// Relations are the use-case relations (columns). Empty unless the topic was loaded with
// KnowledgeTopics.Get with includeUseCaseConfig.
func (kt *KnowledgeTopic) Relations() []UseCaseRelation {
	columns, _ := kt.UseCaseConfig["columns"].([]any)
	out := make([]UseCaseRelation, 0, len(columns))
	for _, c := range columns {
		b, err := json.Marshal(c)
		if err != nil {
			continue
		}
		var r UseCaseRelation
		if json.Unmarshal(b, &r) == nil {
			out = append(out, r)
		}
	}
	return out
}

// KnowledgeUnit is one revision of a knowledge unit (KU). ID is the revision ID records point at.
type KnowledgeUnit struct {
	ID                     string            `json:"id"`
	Name                   string            `json:"knowledge_unit_name"`
	KnowledgeUnitHistoryID string            `json:"knowledge_unit_history_id"`
	ProductHistoryID       string            `json:"product_history_id"`
	MajorVersion           *int              `json:"major_version"`
	MinorVersion           *int              `json:"minor_version"`
	IsLatestApproved       *bool             `json:"is_latest_approved"`
	KnowledgeTopics        []*KnowledgeTopic `json:"knowledge_topics"`
	Raw                    json.RawMessage   `json:"-"`
}

func (ku *KnowledgeUnit) UnmarshalJSON(b []byte) error {
	type plain KnowledgeUnit
	var p plain
	if err := json.Unmarshal(b, &p); err != nil {
		return err
	}
	*ku = KnowledgeUnit(p)
	if ku.ID == "" {
		var alt struct {
			ID string `json:"_id"`
		}
		_ = json.Unmarshal(b, &alt)
		ku.ID = alt.ID
	}
	ku.Raw = append(json.RawMessage(nil), b...)
	return nil
}

// Version is "major.minor", or "" when the unit carries none.
func (ku *KnowledgeUnit) Version() string { return version(ku.MajorVersion, ku.MinorVersion) }

// Product is one revision of a product, with its knowledge units and topics nested.
type Product struct {
	ID               string           `json:"_id"`
	Name             string           `json:"name"`
	ProductHistoryID string           `json:"product_history_id"`
	MajorVersion     *int             `json:"major_version"`
	MinorVersion     *int             `json:"minor_version"`
	IsLatestApproved *bool            `json:"is_latest_approved"`
	RegulatoryStatus *string          `json:"regulatory_status"`
	KnowledgeUnits   []*KnowledgeUnit `json:"knowledge_units"`
	Raw              json.RawMessage  `json:"-"`
}

func (p *Product) UnmarshalJSON(b []byte) error {
	type plain Product
	var q plain
	if err := json.Unmarshal(b, &q); err != nil {
		return err
	}
	*p = Product(q)
	p.Raw = append(json.RawMessage(nil), b...)
	return nil
}

// Version is "major.minor", or "" when the product carries none.
func (p *Product) Version() string { return version(p.MajorVersion, p.MinorVersion) }

// KnowledgeTopics is every topic of every knowledge unit of this product.
func (p *Product) KnowledgeTopics() []*KnowledgeTopic {
	var out []*KnowledgeTopic
	for _, ku := range p.KnowledgeUnits {
		out = append(out, ku.KnowledgeTopics...)
	}
	return out
}

// GlobalElement is a product data or system context collection with its own form.
type GlobalElement struct {
	ID          string          `json:"_id"`
	Name        string          `json:"name"`
	Type        string          `json:"type"`
	Description *string         `json:"description"`
	Schema      map[string]any  `json:"schema"`
	Raw         json.RawMessage `json:"-"`

	fieldsOnce sync.Once
	fields     *FieldMap
}

func (g *GlobalElement) UnmarshalJSON(b []byte) error {
	type plain struct {
		ID          string         `json:"_id"`
		Name        string         `json:"name"`
		Type        string         `json:"type"`
		Description *string        `json:"description"`
		Schema      map[string]any `json:"schema"`
	}
	var p plain
	if err := json.Unmarshal(b, &p); err != nil {
		return err
	}
	g.ID, g.Name, g.Type, g.Description, g.Schema = p.ID, p.Name, p.Type, p.Description, p.Schema
	g.Raw = append(json.RawMessage(nil), b...)
	return nil
}

// Fields are the element's form fields, by certhub-key.
func (g *GlobalElement) Fields() *FieldMap {
	g.fieldsOnce.Do(func() { g.fields = NewFieldMap(g.Schema) })
	return g.fields
}

// TopicVersion is one version of a knowledge topic: its revision in one knowledge unit version.
type TopicVersion struct {
	KTRevisionID string `json:"kt_revision_id"`
	KTHistoryID  string `json:"kt_history_id"`
	KTName       string `json:"kt_name"`
	KURevisionID string `json:"ku_revision_id"`
	KUHistoryID  string `json:"ku_history_id"`
	KUVersion    string `json:"ku_version"`
	IsApproved   bool   `json:"is_approved"`
	Type         string `json:"type"`
}

// RecordContext says where a record lives.
type RecordContext struct {
	LinkedProduct        *string `json:"linked_product"`
	KnowledgeUnitID      *string `json:"knowledge_unit_id"`
	KnowledgeUnitTopicID *string `json:"knowledge_unit_topic_id"`
	FormID               *string `json:"form_id"`
	GlobalElementID      *string `json:"global_element_id"`
}

// Record is a row in a knowledge topic. Data is keyed by opaque form keys; see Values.
type Record struct {
	ID       string          `json:"_id"`
	Name     string          `json:"name"`
	Version  string          `json:"-"`
	Data     map[string]any  `json:"data"`
	Form     map[string]any  `json:"form"`
	ReadOnly *bool           `json:"read_only"`
	Context  *RecordContext  `json:"context"`
	Raw      json.RawMessage `json:"-"`
}

func (r *Record) UnmarshalJSON(b []byte) error {
	type plain Record
	var p struct {
		plain
		Version any `json:"version"`
	}
	if err := json.Unmarshal(b, &p); err != nil {
		return err
	}
	*r = Record(p.plain)
	r.Version = scalarString(p.Version)
	if r.Data == nil {
		r.Data = map[string]any{}
	}
	r.Raw = append(json.RawMessage(nil), b...)
	return nil
}

// KnowledgeTopicID is the KT revision ID the record belongs to, or "".
func (r *Record) KnowledgeTopicID() string {
	if r.Context == nil || r.Context.KnowledgeUnitTopicID == nil {
		return ""
	}
	return *r.Context.KnowledgeUnitTopicID
}

// Values is Data keyed by certhub-key (falling back to label, then form key).
func (r *Record) Values(fields *FieldMap) map[string]any { return fields.FromForm(r.Data) }

// Node is one end of a trace.
type Node struct {
	NodeID  string `json:"node_id"`
	Type    string `json:"type"`
	Version string `json:"-"`
	Deleted bool   `json:"deleted"`
}

func (n *Node) UnmarshalJSON(b []byte) error {
	var p struct {
		NodeID  string `json:"node_id"`
		Type    string `json:"type"`
		Version any    `json:"version"`
		Deleted bool   `json:"deleted"`
	}
	if err := json.Unmarshal(b, &p); err != nil {
		return err
	}
	*n = Node{NodeID: p.NodeID, Type: p.Type, Version: scalarString(p.Version), Deleted: p.Deleted}
	return nil
}

// Trace is a created trace (POST /trace).
type Trace struct {
	ID           string          `json:"id"`
	TraceID      string          `json:"trace_id"`
	Source       string          `json:"source"`
	Target       string          `json:"target"`
	RelationType string          `json:"relation_type"`
	Outdated     bool            `json:"outdated"`
	SourceNode   *Node           `json:"source_node"`
	TargetNode   *Node           `json:"target_node"`
	Raw          json.RawMessage `json:"-"`
}

func (t *Trace) UnmarshalJSON(b []byte) error {
	type plain Trace
	var p plain
	if err := json.Unmarshal(b, &p); err != nil {
		return err
	}
	*t = Trace(p)
	t.Raw = append(json.RawMessage(nil), b...)
	return nil
}

// Link is one node connected to the node asked about.
type Link struct {
	TraceID      string `json:"trace_id"`
	Node         Node   `json:"node"`
	RelationType string `json:"relation_type"`
	Outdated     bool   `json:"outdated"`
	Hops         *int   `json:"hopsAwayFromSource"`
}

// ConnectedNodes are the traces of one node, grouped by the type of the node on the other end.
//
// In the legacy mode Traces.Batch asks for, Tracer fills Edges (endpoints keyed node_id)
// and may leave TargetNodeMap empty; Snapshot reads both.
type ConnectedNodes struct {
	SourceNode    Node              `json:"source_node"`
	TargetNodeMap map[string][]Link `json:"target_node_map"`
	Edges         []map[string]any  `json:"edges"`
}

// Links is every link, of every target type (types in name order).
func (c *ConnectedNodes) Links() []Link {
	var out []Link
	for _, nodeType := range sortedKeys(c.TargetNodeMap) {
		out = append(out, c.TargetNodeMap[nodeType]...)
	}
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func version(major, minor *int) string {
	if major == nil || minor == nil {
		return ""
	}
	return fmt.Sprintf("%d.%d", *major, *minor)
}

// scalarString renders a JSON string or number as a string ("" for null).
func scalarString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		s := fmt.Sprintf("%v", x)
		return strings.TrimSuffix(s, ".0")
	default:
		return fmt.Sprint(x)
	}
}

// normalize is the rule TechDoc and the Frontend use for names: trim, collapse whitespace, lowercase.
func normalize(name string) string { return strings.ToLower(strings.Join(strings.Fields(name), " ")) }
