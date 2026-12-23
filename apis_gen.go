// Generated from specs/apis.toml by tools/gen. DO NOT EDIT: run `make generate`.

package certhub

import (
	"github.com/CertHubCode/certhub-go/api/assetmanagement"
	"github.com/CertHubCode/certhub-go/api/documents"
	"github.com/CertHubCode/certhub-go/api/qms"
	"github.com/CertHubCode/certhub-go/api/records"
	"github.com/CertHubCode/certhub-go/api/techdoc"
	"github.com/CertHubCode/certhub-go/api/tracer"
)

// services maps each generated API to the host label it is served under
// (https://<label>.<environment>.certhub-containers.containers.certhub.tech).
var services = map[string]string{
	"asset_management": "assetmanagement",
	"documents":        "documents",
	"qms":              "qms",
	"records":          "records",
	"techdoc":          "techdoc",
	"tracer":           "tracer",
}

// APIs holds the generated client of every public CertHub API: one method per
// operation, typed request and response models, regenerated from specs/.
// Every call goes through the SDK's transport (API key, retries, errors as *APIError).
type APIs struct {
	AssetManagement *assetmanagement.ClientWithResponses
	Documents       *documents.ClientWithResponses
	QMS             *qms.ClientWithResponses
	Records         *records.ClientWithResponses
	TechDoc         *techdoc.ClientWithResponses
	Tracer          *tracer.ClientWithResponses
}

func newAPIs(t *transport) (*APIs, error) {
	apis := &APIs{}
	var err error
	if apis.AssetManagement, err = assetmanagement.NewClientWithResponses(t.baseURL("asset_management"), assetmanagement.WithHTTPClient(t.doer("asset_management"))); err != nil {
		return nil, err
	}
	if apis.Documents, err = documents.NewClientWithResponses(t.baseURL("documents"), documents.WithHTTPClient(t.doer("documents"))); err != nil {
		return nil, err
	}
	if apis.QMS, err = qms.NewClientWithResponses(t.baseURL("qms"), qms.WithHTTPClient(t.doer("qms"))); err != nil {
		return nil, err
	}
	if apis.Records, err = records.NewClientWithResponses(t.baseURL("records"), records.WithHTTPClient(t.doer("records"))); err != nil {
		return nil, err
	}
	if apis.TechDoc, err = techdoc.NewClientWithResponses(t.baseURL("techdoc"), techdoc.WithHTTPClient(t.doer("techdoc"))); err != nil {
		return nil, err
	}
	if apis.Tracer, err = tracer.NewClientWithResponses(t.baseURL("tracer"), tracer.WithHTTPClient(t.doer("tracer"))); err != nil {
		return nil, err
	}
	return apis, nil
}
