package main

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

var httpMethods = []string{"get", "put", "post", "delete", "options", "head", "patch", "trace"}

var (
	nonWord   = regexp.MustCompile(`\W`)
	nonAlnum  = regexp.MustCompile(`[^0-9a-zA-Z]+`)
	camelEdge = regexp.MustCompile(`([a-z0-9])([A-Z])`)
	underRuns = regexp.MustCompile(`_+`)
)

// snake is the Python SDK's snake() (scripts/generate.py), minus the keyword escape.
func snake(text string) string {
	text = nonAlnum.ReplaceAllString(text, "_")
	text = strings.Trim(strings.ToLower(camelEdge.ReplaceAllString(text, "${1}_${2}")), "_")
	text = underRuns.ReplaceAllString(text, "_")
	if text == "" {
		text = "op"
	}
	if text[0] >= '0' && text[0] <= '9' {
		text = "op_" + text
	}
	return text
}

// shortName strips FastAPI's default operationId suffix: f"{function}{path}" with \W -> "_",
// then f"_{method}" (read_record_records__id__get -> read_record).
func shortName(opID, path, method string) string {
	suffix := nonWord.ReplaceAllString(path, "_") + "_" + method
	if strings.HasSuffix(opID, suffix) && opID != suffix {
		return snake(strings.TrimSuffix(opID, suffix))
	}
	return snake(opID)
}

func longName(opID, method string) string {
	return snake(strings.TrimSuffix(opID, "_"+method))
}

// nameOperations rewrites every operationId to the method name the Python SDK uses, so
// oapi-codegen generates ReadRecord where Python has read_record. Colliding short names
// fall back to the long ones; renames (apis.toml [<api>.names]) win.
func nameOperations(doc map[string]any, renames map[string]string) error {
	paths, _ := doc["paths"].(map[string]any)
	type op struct {
		path, method, id string
		node             map[string]any
	}
	var ops []op
	pathKeys := make([]string, 0, len(paths))
	for p := range paths {
		pathKeys = append(pathKeys, p)
	}
	sort.Strings(pathKeys)
	for _, p := range pathKeys {
		item, _ := paths[p].(map[string]any)
		for _, m := range httpMethods {
			node, ok := item[m].(map[string]any)
			if !ok {
				continue
			}
			id, _ := node["operationId"].(string)
			if id == "" {
				id = m + "_" + p
			}
			ops = append(ops, op{p, m, id, node})
		}
	}

	counts := map[string]int{}
	for _, o := range ops {
		if _, renamed := renames[o.id]; !renamed {
			counts[shortName(o.id, o.path, o.method)]++
		}
	}
	used := map[string]string{}
	unused := map[string]bool{}
	for id := range renames {
		unused[id] = true
	}
	for _, o := range ops {
		name, renamed := renames[o.id]
		if renamed {
			delete(unused, o.id)
		} else {
			name = shortName(o.id, o.path, o.method)
			if counts[name] > 1 {
				name = longName(o.id, o.method)
			}
		}
		if other, taken := used[name]; taken {
			return fmt.Errorf("%q and %q both become %s; name one in apis.toml", o.id, other, name)
		}
		used[name] = o.id
		o.node["operationId"] = name
	}
	if len(unused) > 0 {
		ids := make([]string, 0, len(unused))
		for id := range unused {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		return fmt.Errorf("apis.toml renames operations the spec does not have: %s", strings.Join(ids, ", "))
	}
	return nil
}
