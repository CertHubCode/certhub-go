// Command gen generates the CertHub API clients in api/<name>/ from specs/.
//
//	go run ./gen            (from tools/) regenerate api/ and apis_gen.go
//	go run ./gen -check     fail when the committed code differs from what the specs give
//
// specs/ holds the public part of each CertHub API exactly as the Python SDK
// (CertHubCode/certhub-python, schemas/ and apis.toml) publishes it: x-public operations
// only, fetched from prod. This tool never decides what is public; it only
//
//  1. names the operations the way the Python SDK does (operationId minus FastAPI's
//     path-and-method suffix, renames from apis.toml), so both SDKs read alike;
//  2. converts the documents from OpenAPI 3.1 (what FastAPI emits) to 3.0, the version
//     oapi-codegen reads (see convert.go);
//  3. runs oapi-codegen (models + client) per API.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"go/format"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/oapi-codegen/oapi-codegen/v2/pkg/codegen"
	"github.com/pelletier/go-toml/v2"
)

// API is one entry of specs/apis.toml (shared with the Python SDK).
type API struct {
	URL     string            `toml:"url"`
	Host    string            `toml:"host"`
	Class   string            `toml:"class"`
	Exclude []string          `toml:"exclude"`
	Names   map[string]string `toml:"names"`
}

func main() {
	root := flag.String("root", "..", "repository root (holds specs/ and api/)")
	check := flag.Bool("check", false, "compare instead of write; exit 1 on drift")
	flag.Parse()

	files, err := generateAll(*root)
	if err != nil {
		fmt.Fprintln(os.Stderr, "gen:", err)
		os.Exit(1)
	}
	if *check {
		var drift []string
		for path, content := range files {
			current, err := os.ReadFile(filepath.Join(*root, path))
			if err != nil || !bytes.Equal(current, content) {
				drift = append(drift, path)
			}
		}
		sort.Strings(drift)
		if len(drift) > 0 {
			fmt.Fprintf(os.Stderr, "generated code is out of date: %s\nRun `make generate` and commit the result.\n", strings.Join(drift, ", "))
			os.Exit(1)
		}
		fmt.Println("generated code is up to date")
		return
	}
	for path, content := range files {
		full := filepath.Join(*root, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			fmt.Fprintln(os.Stderr, "gen:", err)
			os.Exit(1)
		}
		if err := os.WriteFile(full, content, 0o644); err != nil {
			fmt.Fprintln(os.Stderr, "gen:", err)
			os.Exit(1)
		}
	}
	fmt.Printf("generated %d files\n", len(files))
}

func loadAPIs(root string) (map[string]API, error) {
	raw, err := os.ReadFile(filepath.Join(root, "specs", "apis.toml"))
	if err != nil {
		return nil, err
	}
	apis := map[string]API{}
	if err := toml.Unmarshal(raw, &apis); err != nil {
		return nil, fmt.Errorf("specs/apis.toml: %w", err)
	}
	return apis, strays(root, apis)
}

// strays refuses a spec or generated package apis.toml no longer names (an API
// certhub-python dropped): the generator never deletes, so it says what to remove.
func strays(root string, apis map[string]API) error {
	known := map[string]bool{}
	for name := range apis {
		known["specs/"+name+".json"] = true
		known["api/"+pkgName(name)] = true
	}
	var stray []string
	specs, _ := filepath.Glob(filepath.Join(root, "specs", "*.json"))
	pkgs, _ := filepath.Glob(filepath.Join(root, "api", "*"))
	for _, path := range append(specs, pkgs...) {
		rel, err := filepath.Rel(root, path)
		if err == nil && !known[filepath.ToSlash(rel)] {
			stray = append(stray, filepath.ToSlash(rel))
		}
	}
	if len(stray) > 0 {
		sort.Strings(stray)
		return fmt.Errorf("not in specs/apis.toml, remove them: %s", strings.Join(stray, ", "))
	}
	return nil
}

func generateAll(root string) (map[string][]byte, error) {
	apis, err := loadAPIs(root)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(apis))
	for name := range apis {
		if _, err := os.Stat(filepath.Join(root, "specs", name+".json")); err == nil {
			names = append(names, name)
		}
	}
	sort.Strings(names)

	files := map[string][]byte{}
	for _, name := range names {
		code, err := generateOne(root, name, apis[name])
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		files[filepath.Join("api", pkgName(name), "client.gen.go")] = code
	}
	apisGo, err := renderAPIs(names, apis)
	if err != nil {
		return nil, err
	}
	files["apis_gen.go"] = apisGo
	return files, nil
}

func generateOne(root, name string, api API) ([]byte, error) {
	raw, err := os.ReadFile(filepath.Join(root, "specs", name+".json"))
	if err != nil {
		return nil, err
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	if err := nameOperations(doc, api.Names); err != nil {
		return nil, err
	}
	converted, err := json.Marshal(ToOpenAPI30(doc))
	if err != nil {
		return nil, err
	}
	loader := openapi3.NewLoader()
	spec, err := loader.LoadFromData(converted)
	if err != nil {
		return nil, fmt.Errorf("load converted spec: %w", err)
	}
	version := "certhub-go"
	code, err := codegen.Generate(spec, codegen.Configuration{
		PackageName: pkgName(name),
		Generate:    codegen.GenerateOptions{Models: true, Client: true},
		Compatibility: codegen.CompatibilityOptions{
			AlwaysPrefixEnumValues: true,
		},
		OutputOptions: codegen.OutputOptions{
			NameNormalizer: string(codegen.NameNormalizerFunctionToCamelCaseWithInitialisms),
			// "<Op>Response" (the default) collides with schemas such as AssetManagement's
			// UploadFileResponse, so the wrapper of an HTTP answer is "<Op>Result".
			ResponseTypeSuffix: "Result",
		},
		NoVCSVersionOverride: &version,
	})
	if err != nil {
		return nil, fmt.Errorf("oapi-codegen: %w", err)
	}
	header := fmt.Sprintf("// Generated from specs/%s.json by tools/gen. DO NOT EDIT: run `make generate`.\n\n", name)
	return []byte(header + code), nil
}

// pkgName is the Go package of an API: asset_management -> assetmanagement.
func pkgName(name string) string { return strings.ReplaceAll(name, "_", "") }

// goName is the exported Go identifier of an API: asset_management -> AssetManagement.
func goName(name string) string {
	special := map[string]string{"techdoc": "TechDoc", "qms": "QMS"}
	if s, ok := special[name]; ok {
		return s
	}
	parts := strings.Split(name, "_")
	for i, p := range parts {
		parts[i] = strings.ToUpper(p[:1]) + p[1:]
	}
	return strings.Join(parts, "")
}

func renderAPIs(names []string, apis map[string]API) ([]byte, error) {
	var b strings.Builder
	b.WriteString("// Generated from specs/apis.toml by tools/gen. DO NOT EDIT: run `make generate`.\n\n")
	b.WriteString("package certhub\n\nimport (\n")
	for _, n := range names {
		fmt.Fprintf(&b, "\t%q\n", "github.com/CertHubCode/certhub-go/api/"+pkgName(n))
	}
	b.WriteString(")\n\n")
	b.WriteString("// services maps each generated API to the host label it is served under\n")
	b.WriteString("// (https://<label>.<environment>.certhub-containers.containers.certhub.tech).\n")
	b.WriteString("var services = map[string]string{\n")
	for _, n := range names {
		fmt.Fprintf(&b, "\t%q: %q,\n", n, apis[n].Host)
	}
	b.WriteString("}\n\n")
	b.WriteString("// APIs holds the generated client of every public CertHub API: one method per\n")
	b.WriteString("// operation, typed request and response models, regenerated from specs/.\n")
	b.WriteString("// Every call goes through the SDK's transport (API key, retries, errors as *APIError).\n")
	b.WriteString("type APIs struct {\n")
	for _, n := range names {
		fmt.Fprintf(&b, "\t%s *%s.ClientWithResponses\n", goName(n), pkgName(n))
	}
	b.WriteString("}\n\n")
	b.WriteString("func newAPIs(t *transport) (*APIs, error) {\n\tapis := &APIs{}\n\tvar err error\n")
	for _, n := range names {
		fmt.Fprintf(&b, "\tif apis.%s, err = %s.NewClientWithResponses(t.baseURL(%q), %s.WithHTTPClient(t.doer(%q))); err != nil {\n\t\treturn nil, err\n\t}\n",
			goName(n), pkgName(n), n, pkgName(n), n)
	}
	b.WriteString("\treturn apis, nil\n}\n")
	return format.Source([]byte(b.String()))
}
