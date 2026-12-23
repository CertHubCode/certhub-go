package main

import (
	"encoding/json"
	"testing"
)

func roundTrip(t *testing.T, in string) string {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal([]byte(in), &doc); err != nil {
		t.Fatal(err)
	}
	before, _ := json.Marshal(doc)
	out, _ := json.Marshal(ToOpenAPI30(doc))
	if after, _ := json.Marshal(doc); string(after) != string(before) {
		t.Fatal("ToOpenAPI30 modified its input")
	}
	return string(out)
}

func TestToOpenAPI30RewritesWhatFastAPIEmits(t *testing.T) {
	cases := map[string]struct{ in, want string }{
		"nullable ref": {
			`{"components":{"schemas":{"A":{"properties":{"b":{"anyOf":[{"$ref":"#/components/schemas/B"},{"type":"null"}]}}}}}}`,
			`{"components":{"schemas":{"A":{"properties":{"b":{"allOf":[{"$ref":"#/components/schemas/B"}],"nullable":true}}}}},"openapi":"3.0.3"}`,
		},
		"nullable scalar": {
			`{"x":{"anyOf":[{"type":"string","maxLength":3},{"type":"null"}],"title":"X"}}`,
			`{"openapi":"3.0.3","x":{"maxLength":3,"nullable":true,"title":"X","type":"string"}}`,
		},
		"type array": {`{"x":{"type":["integer","null"]}}`, `{"openapi":"3.0.3","x":{"nullable":true,"type":"integer"}}`},
		"const":      {`{"x":{"const":"a"},"y":{"const":true,"type":"boolean"}}`, `{"openapi":"3.0.3","x":{"enum":["a"]},"y":{"type":"boolean"}}`},
		"examples":   {`{"x":{"examples":["e1","e2"]}}`, `{"openapi":"3.0.3","x":{"example":"e1"}}`},
		"binary":     {`{"x":{"type":"string","contentMediaType":"application/octet-stream"}}`, `{"openapi":"3.0.3","x":{"format":"binary","type":"string"}}`},
		"property names are not schemas": {
			`{"x":{"properties":{"const":{"type":"string"},"examples":{"type":"string"}}}}`,
			`{"openapi":"3.0.3","x":{"properties":{"const":{"type":"string"},"examples":{"type":"string"}}}}`,
		},
	}
	for name, tc := range cases {
		if got := roundTrip(t, tc.in); got != tc.want {
			t.Errorf("%s:\n got  %s\n want %s", name, got, tc.want)
		}
	}
}

func TestDiscriminatorPropertiesBecomeRequired(t *testing.T) {
	got := roundTrip(t, `{"components":{"schemas":{
		"U":{"oneOf":[{"$ref":"#/components/schemas/A"},{"$ref":"#/components/schemas/B"}],"discriminator":{"propertyName":"kind"}},
		"A":{"properties":{"kind":{"const":"a"}}},
		"B":{"properties":{"kind":{"const":"b"}},"required":["kind"]}}}}`)
	var doc struct {
		Components struct {
			Schemas map[string]struct {
				Required []string `json:"required"`
			} `json:"schemas"`
		} `json:"components"`
	}
	_ = json.Unmarshal([]byte(got), &doc)
	for _, name := range []string{"A", "B"} {
		if r := doc.Components.Schemas[name].Required; len(r) != 1 || r[0] != "kind" {
			t.Errorf("%s required %v", name, r)
		}
	}
}
