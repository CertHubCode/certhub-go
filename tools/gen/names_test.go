package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestShortNamesFollowThePythonSDK(t *testing.T) {
	for _, tc := range []struct{ id, path, method, want string }{
		{"read_record_records__id__get", "/records/{id}", "get", "read_record"},
		{"list_records_records__get", "/records/", "get", "list_records"},
		{"batchRetrieveTraces", "/traces/batch/list", "post", "batch_retrieve_traces"},
		{"_records__get", "/records/", "get", "records_get"},
	} {
		if got := shortName(tc.id, tc.path, tc.method); got != tc.want {
			t.Errorf("%s: %s, want %s", tc.id, got, tc.want)
		}
	}
}

func ops(ids ...string) map[string]any {
	paths := map[string]any{}
	for i, id := range ids {
		paths["/p"+strings.Repeat("x", i)] = map[string]any{"get": map[string]any{"operationId": id}}
	}
	return map[string]any{"paths": paths}
}

func opIDs(doc map[string]any) []string {
	var out []string
	for _, p := range []string{"/p", "/px", "/pxx"} {
		if item, ok := doc["paths"].(map[string]any)[p].(map[string]any); ok {
			out = append(out, item["get"].(map[string]any)["operationId"].(string))
		}
	}
	return out
}

func TestCollidingShortNamesFallBackToTheLongOnes(t *testing.T) {
	doc := ops("get_item_p_get", "get_item_px_get")
	if err := nameOperations(doc, nil); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(opIDs(doc), ","); got != "get_item_p,get_item_px" {
		t.Fatalf("names %s", got)
	}
}

func TestRenamesWinAndUnknownRenamesFail(t *testing.T) {
	doc := ops("get_item_p_get", "other_px_get")
	if err := nameOperations(doc, map[string]string{"other_px_get": "fetch_other"}); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(opIDs(doc), ","); got != "get_item,fetch_other" {
		t.Fatalf("names %s", got)
	}
	err := nameOperations(ops("a_p_get"), map[string]string{"gone_get": "x"})
	if err == nil || !strings.Contains(err.Error(), "gone_get") {
		t.Fatalf("got %v", err)
	}
	err = nameOperations(ops("a_p_get", "b_px_get"), map[string]string{"b_px_get": "a"})
	if err == nil || !strings.Contains(err.Error(), "both become") {
		t.Fatalf("got %v", err)
	}
}

func TestSpecsAndPackagesNotInAPIsTomlAreRefused(t *testing.T) {
	root := t.TempDir()
	for _, dir := range []string{"specs", "api/records", "api/gone"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{"specs/records.json", "specs/old.json"} {
		if err := os.WriteFile(filepath.Join(root, f), []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	err := strays(root, map[string]API{"records": {}})
	if err == nil || !strings.Contains(err.Error(), "api/gone, specs/old.json") {
		t.Fatalf("got %v", err)
	}
	if err := strays(root, map[string]API{"records": {}, "old": {}, "gone": {}}); err != nil {
		t.Fatal(err)
	}
}
