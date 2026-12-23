package certhub_test

import (
	"context"
	"errors"
	"fmt"
	"log"

	certhub "github.com/CertHubCode/certhub-go"
)

// The key comes from CERTHUB_API_KEY, the environment from CERTHUB_ENVIRONMENT (prod by default).
func Example() {
	ch, err := certhub.New(certhub.Options{})
	if err != nil {
		log.Fatal(err)
	}
	ctx := context.Background()

	// Everything about a product's topics, joined: records by certhub-key, traces named
	// by the use case.
	snap, err := ch.Snapshot(ctx, "<product history id>", &certhub.SnapshotOptions{
		Topics: []string{"System Requirements", "Verification"},
	})
	if err != nil {
		log.Fatal(err)
	}
	cov, _ := snap.Coverage("System Requirements", "Verification", "")
	fmt.Println(cov) // System Requirements -> Verification: 41/42 covered
	for _, item := range cov.Uncovered {
		fmt.Println("missing:", item.Name())
	}
}

// Upsert is safe to re-run: a CI job that writes its release record twice still leaves one.
func ExampleRecords_Upsert() {
	ch, _ := certhub.New(certhub.Options{})
	ctx := context.Background()
	topic, err := ch.KnowledgeTopics.Resolve(ctx, "<product history id>", "Release Records", nil)
	if err != nil {
		log.Fatal(err)
	}
	res, err := ch.Records.Upsert(ctx, topic,
		map[string]any{"release-number": "1.4.0"},
		certhub.RecordInput{Name: "Release 1.4.0", Values: map[string]any{"evidence-url": "https://ci.example/run/1"}})
	var dup *certhub.DuplicateRecordsError
	switch {
	case errors.As(err, &dup):
		log.Fatalf("%d records match, fix them in CertHub first", len(dup.Records))
	case errors.Is(err, certhub.ErrReadOnly):
		log.Fatal("the topic's version is approved: write to a draft")
	case err != nil:
		log.Fatal(err)
	}
	fmt.Println(res.Action, res.Record.ID)
}

// Connect links two records the way the use-case columns in the dashboard do.
func ExampleClient_Connect() {
	ch, _ := certhub.New(certhub.Options{})
	conn, err := ch.Connect(context.Background(), "<requirement record id>", "<test record id>", "Verified By")
	if errors.Is(err, certhub.ErrConnectionNotAllowed) {
		log.Fatal(err) // the message lists the relations the use case has
	}
	fmt.Println(conn.Relation.RelationName, conn.Trace.TraceID)
}

// Every public operation is also available as a generated, strictly typed client.
func ExampleClient_API() {
	ch, _ := certhub.New(certhub.Options{})
	res, err := ch.API.QMS.ListSopsWithResponse(context.Background(), nil)
	if err != nil {
		log.Fatal(err)
	}
	for _, sop := range *res.JSON200 {
		fmt.Println(sop.Name)
	}
}
