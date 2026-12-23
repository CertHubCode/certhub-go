package main

import "sort"

// ToOpenAPI30 converts a FastAPI OpenAPI 3.1 document to 3.0.3 for oapi-codegen, which
// reads only 3.0. It touches only what FastAPI emits and 3.0 lacks:
//
//   - anyOf/oneOf with a {"type": "null"} branch -> the other branch(es) + nullable
//     (a single $ref becomes allOf [$ref] so the nullable flag has a place to live);
//   - "type": [X, "null"] -> "type": X + nullable;
//   - const -> a one-value enum (not for booleans: oapi-codegen cannot type those);
//   - examples (a list) -> example (the first);
//   - contentMediaType/contentEncoding -> format: binary;
//   - a discriminator's property becomes required in every variant: oapi-codegen types
//     an optional one as a pointer and then generates code that assigns a string to it.
//
// The input is not modified.
func ToOpenAPI30(doc map[string]any) map[string]any {
	out, _ := convertNode(doc).(map[string]any)
	out["openapi"] = "3.0.3"
	schemas := map[string]any{}
	if comps, ok := out["components"].(map[string]any); ok {
		if s, ok := comps["schemas"].(map[string]any); ok {
			schemas = s
		}
	}
	requireDiscriminators(out, schemas)
	return out
}

func isNull(v any) bool {
	m, ok := v.(map[string]any)
	return ok && len(m) == 1 && m["type"] == "null"
}

func convertNode(node any) any { return convertNamed(node, false) }

// convertNamed copies node, rewriting every schema in it. A map of property names
// (named) is not a schema itself, so a property called "const" or "examples" stays.
func convertNamed(node any, named bool) any {
	switch n := node.(type) {
	case []any:
		out := make([]any, len(n))
		for i, v := range n {
			out[i] = convertNamed(v, false)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(n))
		for k, v := range n {
			out[k] = convertNamed(v, !named && (k == "properties" || k == "patternProperties"))
		}
		if !named {
			convertSchema(out)
		}
		return out
	default:
		return node
	}
}

func convertSchema(n map[string]any) {
	for _, key := range []string{"anyOf", "oneOf"} {
		alts, ok := n[key].([]any)
		if !ok {
			continue
		}
		var rest []any
		hasNull := false
		for _, a := range alts {
			if isNull(a) {
				hasNull = true
			} else {
				rest = append(rest, a)
			}
		}
		if !hasNull {
			continue
		}
		delete(n, key)
		n["nullable"] = true
		switch {
		case len(rest) == 1:
			only, _ := rest[0].(map[string]any)
			if _, isRef := only["$ref"]; isRef {
				n["allOf"] = []any{only}
			} else {
				for k, v := range only {
					if _, exists := n[k]; !exists {
						n[k] = v
					}
				}
			}
		case len(rest) > 1:
			n[key] = rest
		}
	}
	if types, ok := n["type"].([]any); ok {
		var kept []any
		for _, t := range types {
			if t == "null" {
				n["nullable"] = true
			} else {
				kept = append(kept, t)
			}
		}
		if len(kept) == 1 {
			n["type"] = kept[0]
		} else {
			n["type"] = kept
		}
	}
	if c, ok := n["const"]; ok {
		delete(n, "const")
		if _, isBool := c.(bool); !isBool {
			n["enum"] = []any{c}
		}
	}
	if ex, ok := n["examples"].([]any); ok {
		if _, has := n["example"]; !has {
			delete(n, "examples")
			if len(ex) > 0 {
				n["example"] = ex[0]
			}
		}
	}
	_, media := n["contentMediaType"]
	_, encoding := n["contentEncoding"]
	if media || encoding {
		delete(n, "contentMediaType")
		delete(n, "contentEncoding")
		if _, has := n["format"]; !has {
			n["format"] = "binary"
		}
	}
}

func requireDiscriminators(node any, schemas map[string]any) {
	switch n := node.(type) {
	case []any:
		for _, v := range n {
			requireDiscriminators(v, schemas)
		}
	case map[string]any:
		if d, ok := n["discriminator"].(map[string]any); ok {
			prop, _ := d["propertyName"].(string)
			var refs []string
			for _, key := range []string{"oneOf", "anyOf"} {
				alts, _ := n[key].([]any)
				for _, a := range alts {
					if m, ok := a.(map[string]any); ok {
						if r, ok := m["$ref"].(string); ok {
							refs = append(refs, r)
						}
					}
				}
			}
			if mapping, ok := d["mapping"].(map[string]any); ok {
				for _, v := range mapping {
					if r, ok := v.(string); ok {
						refs = append(refs, r)
					}
				}
			}
			sort.Strings(refs)
			for _, r := range refs {
				target, ok := schemas[refName(r)].(map[string]any)
				if !ok || prop == "" {
					continue
				}
				props, _ := target["properties"].(map[string]any)
				if _, has := props[prop]; !has {
					continue
				}
				required, _ := target["required"].([]any)
				found := false
				for _, q := range required {
					if q == prop {
						found = true
					}
				}
				if !found {
					target["required"] = append(required, prop)
				}
			}
		}
		keys := make([]string, 0, len(n))
		for k := range n {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			requireDiscriminators(n[k], schemas)
		}
	}
}

func refName(ref string) string {
	for i := len(ref) - 1; i >= 0; i-- {
		if ref[i] == '/' {
			return ref[i+1:]
		}
	}
	return ref
}
