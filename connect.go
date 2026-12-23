package certhub

import (
	"context"
	"fmt"
	"strings"
)

// Connection is a use-case connection made by Client.Connect.
type Connection struct {
	Trace       *Trace
	Relation    UseCaseRelation
	SourceTopic *KnowledgeTopic
}

// Connect connects two records the way the CertHub use-case columns do. This is what the
// dashboard does when a record is picked in a use-case column, across three services:
//
//  1. Records: load both records to learn their knowledge topics.
//  2. Tech Doc: load the source topic's use-case relations and the target topic's
//     history ID, and pick the relation that points at the target topic (relation names
//     it when there are several, e.g. "Verified By").
//  3. Tracer: create a connected_within_use_case trace, both ways when the relation is
//     bidirectional, so it shows in the right column on both sides.
//
// It returns ErrConnectionNotAllowed when the use case does not connect the two topics,
// and ErrAmbiguousRelation when relation is needed.
func (c *Client) Connect(ctx context.Context, sourceID, targetID, relation string) (*Connection, error) {
	src, err := c.Records.Get(ctx, sourceID)
	if err != nil {
		return nil, err
	}
	tgt, err := c.Records.Get(ctx, targetID)
	if err != nil {
		return nil, err
	}
	if src.KnowledgeTopicID() == "" || tgt.KnowledgeTopicID() == "" {
		return nil, fmt.Errorf("%w: both records must belong to a knowledge topic", ErrConnectionNotAllowed)
	}
	sourceTopic, err := c.KnowledgeTopics.Get(ctx, src.KnowledgeTopicID(), true)
	if err != nil {
		return nil, err
	}
	targetHistoryID := sourceTopic.KnowledgeTopicHistoryID
	if tgt.KnowledgeTopicID() != src.KnowledgeTopicID() {
		targetTopic, err := c.KnowledgeTopics.Get(ctx, tgt.KnowledgeTopicID(), false)
		if err != nil {
			return nil, err
		}
		targetHistoryID = targetTopic.KnowledgeTopicHistoryID
	}
	chosen, err := pickRelation(sourceTopic, targetHistoryID, relation)
	if err != nil {
		return nil, err
	}
	trace, err := c.Traces.Create(ctx, TraceInput{
		Source:        src.ID,
		Target:        tgt.ID,
		RelationType:  UseCaseRelationType,
		Bidirectional: chosen.Bidirection,
		ManualSource:  "use_case",
	})
	if err != nil {
		return nil, err
	}
	return &Connection{Trace: trace, Relation: chosen, SourceTopic: sourceTopic}, nil
}

func pickRelation(topic *KnowledgeTopic, targetHistoryID, relation string) (UseCaseRelation, error) {
	relations := topic.Relations()
	var toTarget []UseCaseRelation
	for _, r := range relations {
		if targetHistoryID != "" && r.TargetKnowledgeTopicHistoryID == targetHistoryID {
			toTarget = append(toTarget, r)
		}
	}
	if relation != "" {
		var named []UseCaseRelation
		for _, r := range toTarget {
			if normalize(r.RelationName) == normalize(relation) {
				named = append(named, r)
			}
		}
		if len(named) == 0 {
			return UseCaseRelation{}, fmt.Errorf("%w: %q has no relation %q to that record's topic. Relations to it: %s",
				ErrConnectionNotAllowed, topic.Name, relation, relationNames(toTarget))
		}
		toTarget = named
	}
	if len(toTarget) == 0 {
		var available []string
		for _, r := range relations {
			available = append(available, r.RelationName+" -> "+r.TargetKnowledgeTopicName)
		}
		list := strings.Join(available, ", ")
		if list == "" {
			list = "none (the topic is not part of a use case)"
		}
		return UseCaseRelation{}, fmt.Errorf("%w: the use case of %q does not connect it to that record's topic. Its relations: %s. "+
			"Use Traces.Create for a plain trace instead", ErrConnectionNotAllowed, topic.Name, list)
	}
	if len(toTarget) > 1 {
		return UseCaseRelation{}, fmt.Errorf("%w: several relations fit; pass one of: %s", ErrAmbiguousRelation, relationNames(toTarget))
	}
	return toTarget[0], nil
}

func relationNames(relations []UseCaseRelation) string {
	if len(relations) == 0 {
		return "none"
	}
	names := make([]string, len(relations))
	for i, r := range relations {
		names[i] = fmt.Sprintf("%q", r.RelationName)
	}
	return strings.Join(names, ", ")
}
