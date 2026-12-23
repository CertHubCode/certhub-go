package certhub

import (
	"fmt"
	"sort"
	"strings"
)

// Field is one value-carrying field of a knowledge topic's form.
type Field struct {
	FormKey    string // opaque, e.g. textfield_xd6x5; changes when the form is edited
	CertHubKey string // stable, from properties["certhub-key"]; "" when not set
	Label      string
	Type       string
}

// Name is the stable name if there is one, else the label, else the form key.
func (f Field) Name() string { return firstNonEmpty(f.CertHubKey, f.Label, f.FormKey) }

// FieldMap translates between a form's opaque keys and stable names.
//
// Record data is keyed by form keys such as textfield_xd6x5. Each field may carry a
// certhub-key that stays stable; lookups accept a certhub-key first, then a form key,
// then an exact label.
type FieldMap struct {
	fields       []Field
	byCertHubKey map[string]Field
	byFormKey    map[string]Field
	byLabel      map[string]Field
}

// Form-js layout components hold other components; they carry no value themselves.
var containerKeys = []string{"components", "columns", "rows"}

func walkComponents(components any, visit func(map[string]any)) {
	list, ok := components.([]any)
	if !ok {
		return
	}
	for _, c := range list {
		m, ok := c.(map[string]any)
		if !ok {
			continue
		}
		visit(m)
		for _, key := range containerKeys {
			walkComponents(m[key], visit)
		}
	}
}

// NewFieldMap builds the map from a form-js schema (a knowledge topic's knowledge_topic_schema).
func NewFieldMap(schema map[string]any) *FieldMap {
	fm := &FieldMap{byCertHubKey: map[string]Field{}, byFormKey: map[string]Field{}, byLabel: map[string]Field{}}
	walkComponents(schema["components"], func(c map[string]any) {
		key, _ := c["key"].(string)
		if key == "" {
			return
		}
		f := Field{FormKey: key}
		if props, ok := c["properties"].(map[string]any); ok {
			f.CertHubKey, _ = props["certhub-key"].(string)
		}
		f.Label, _ = c["label"].(string)
		f.Type, _ = c["type"].(string)
		fm.fields = append(fm.fields, f)
	})
	for _, f := range fm.fields {
		if f.CertHubKey != "" {
			fm.byCertHubKey[f.CertHubKey] = f
		}
		fm.byFormKey[f.FormKey] = f
		if f.Label != "" {
			if _, seen := fm.byLabel[f.Label]; !seen {
				fm.byLabel[f.Label] = f
			}
		}
	}
	return fm
}

// All is every field, including those without a certhub-key.
func (fm *FieldMap) All() []Field { return append([]Field(nil), fm.fields...) }

// Keys are the certhub-keys of the form, sorted.
func (fm *FieldMap) Keys() []string {
	keys := make([]string, 0, len(fm.byCertHubKey))
	for k := range fm.byCertHubKey {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// Get finds a field by certhub-key, form key or exact label.
func (fm *FieldMap) Get(name string) (Field, error) {
	if f, ok := fm.byCertHubKey[name]; ok {
		return f, nil
	}
	if f, ok := fm.byFormKey[name]; ok {
		return f, nil
	}
	if f, ok := fm.byLabel[name]; ok {
		return f, nil
	}
	known := strings.Join(fm.Keys(), ", ")
	if known == "" {
		known = "none"
	}
	return Field{}, fmt.Errorf("%w: no field %q in this knowledge topic. Fields with a certhub-key: %s. "+
		"Set a certhub-key on the field in CertHub's form builder to write it by name", ErrFieldNotFound, name, known)
}

// ToForm turns {"release-number": "1.0"} into {"textfield_xd6x5": "1.0"}. Unknown names are an error.
func (fm *FieldMap) ToForm(values map[string]any) (map[string]any, error) {
	out := make(map[string]any, len(values))
	for name, v := range values {
		f, err := fm.Get(name)
		if err != nil {
			return nil, err
		}
		out[f.FormKey] = v
	}
	return out, nil
}

// FromForm turns record data into {certhub-key or label or form key: value}. Unknown keys pass through.
func (fm *FieldMap) FromForm(data map[string]any) map[string]any {
	out := make(map[string]any, len(data))
	for k, v := range data {
		if f, ok := fm.byFormKey[k]; ok {
			out[f.Name()] = v
		} else {
			out[k] = v
		}
	}
	return out
}
