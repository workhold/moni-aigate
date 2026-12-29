package catalog

import (
	"testing"

	"github.com/moni-ai/moni-aigate/internal/provider"
)

func sub2APIAccountResource() provider.Sub2APIAdminResource {
	return provider.Sub2APIAdminResource{
		Type: "account",
		ID:   "7",
		Name: "account",
		Fields: []provider.Sub2APIAdminField{
			{Name: "platform", Value: "openai"},
			{Name: "status", Value: "active"},
		},
	}
}

func sub2APIGroupResource() provider.Sub2APIAdminResource {
	return provider.Sub2APIAdminResource{
		Type: "group",
		ID:   "7",
		Name: "group",
		Fields: []provider.Sub2APIAdminField{
			{Name: "platform", Value: "openai"},
			{Name: "status", Value: "active"},
		},
		Models: []string{"gpt-5", "gpt-5-mini"},
	}
}

func TestValidSub2APIResourceRejectsUnsafeHistoricalProjection(t *testing.T) {
	tests := []struct {
		name string
		base func() provider.Sub2APIAdminResource
		edit func(*provider.Sub2APIAdminResource)
	}{
		{name: "unknown type", base: sub2APIAccountResource, edit: func(resource *provider.Sub2APIAdminResource) { resource.Type = "tenant" }},
		{name: "zero id", base: sub2APIAccountResource, edit: func(resource *provider.Sub2APIAdminResource) { resource.ID = "0" }},
		{name: "leading zero id", base: sub2APIAccountResource, edit: func(resource *provider.Sub2APIAdminResource) { resource.ID = "07" }},
		{name: "prefixed id", base: sub2APIAccountResource, edit: func(resource *provider.Sub2APIAdminResource) { resource.ID = "account:7" }},
		{name: "duplicate field", base: sub2APIAccountResource, edit: func(resource *provider.Sub2APIAdminResource) {
			resource.Fields = append(resource.Fields, provider.Sub2APIAdminField{Name: "status", Value: "active"})
		}},
		{name: "unknown field", base: sub2APIAccountResource, edit: func(resource *provider.Sub2APIAdminResource) {
			resource.Fields = append(resource.Fields, provider.Sub2APIAdminField{Name: "credentials", Value: "token"})
		}},
		{name: "missing required field", base: sub2APIAccountResource, edit: func(resource *provider.Sub2APIAdminResource) { resource.Fields = resource.Fields[:1] }},
		{name: "models on account", base: sub2APIAccountResource, edit: func(resource *provider.Sub2APIAdminResource) { resource.Models = []string{"gpt-5"} }},
		{name: "duplicate model", base: sub2APIGroupResource, edit: func(resource *provider.Sub2APIAdminResource) { resource.Models = []string{"gpt-5", "gpt-5"} }},
		{name: "unsafe model", base: sub2APIGroupResource, edit: func(resource *provider.Sub2APIAdminResource) { resource.Models = []string{"gpt-5\nsecret"} }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			resource := test.base()
			test.edit(&resource)
			if validSub2APIResource(resource, map[string]struct{}{}) {
				t.Fatalf("unsafe resource accepted: %#v", resource)
			}
		})
	}
}

func TestValidSub2APIResourceScopesDuplicateIDsByType(t *testing.T) {
	seen := map[string]struct{}{}
	account := sub2APIAccountResource()
	group := sub2APIGroupResource()
	if !validSub2APIResource(account, seen) || !validSub2APIResource(group, seen) {
		t.Fatalf("same numeric ID across resource types must remain safe: %#v", seen)
	}
	duplicate := sub2APIAccountResource()
	if validSub2APIResource(duplicate, seen) {
		t.Fatal("duplicate account resource ID accepted")
	}
}

func TestSub2APIResourceFieldContractIncludesOnlySafeFields(t *testing.T) {
	for _, kind := range []string{"account", "group", "proxy"} {
		allowed, required, ok := sub2APIResourceFieldContract(kind)
		if !ok || len(allowed) == 0 || len(required) == 0 {
			t.Fatalf("missing contract for %s", kind)
		}
		for field := range required {
			if _, ok := allowed[field]; !ok {
				t.Fatalf("required field %s absent from allowed set for %s", field, kind)
			}
		}
	}
}
