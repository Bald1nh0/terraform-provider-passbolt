package provider

import (
	"encoding/json"
	"net/http"
	"testing"

	"terraform-provider-passbolt/tools"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/passbolt/go-passbolt/api"
)

const (
	passwordLookupTestID     = "aaaaaaaa-4444-4555-8aaa-aaaaaaaaaa01"
	passwordLookupTestTypeID = "aaaaaaaa-4444-4555-8aaa-aaaaaaaaaa02"
	passwordLookupTestFolder = "aaaaaaaa-4444-4555-8aaa-aaaaaaaaaa03"
	passwordLookupTestName   = "Fixture password"
	passwordLookupTestUser   = "fixture-user"
	passwordLookupTestURI    = "https://fixture.example.com"
)

func TestPasswordDataSourceReadsMetadataTypeActual(t *testing.T) {
	t.Parallel()

	for _, format := range []string{"v4", "v5"} {
		t.Run(format, func(t *testing.T) {
			t.Parallel()

			ctx := t.Context()
			requests := make(map[string]int)
			client := newPasswordLookupTestClient(t, format, requests)
			source := &passwordDataSource{client: &tools.PassboltClient{Client: client}}
			var schemaResponse datasource.SchemaResponse
			source.Schema(ctx, datasource.SchemaRequest{}, &schemaResponse)
			state := tfsdk.State{
				Schema: schemaResponse.Schema,
				Raw:    tftypes.NewValue(schemaResponse.Schema.Type().TerraformType(ctx), nil),
			}
			config := state
			input := passwordDataSourceModel{ID: types.StringValue(passwordLookupTestID)}
			if diags := config.Set(ctx, &input); diags.HasError() {
				t.Fatalf("setting data source configuration: %v", diags)
			}

			resp := datasource.ReadResponse{State: state}
			source.Read(ctx, datasource.ReadRequest{Config: tfsdk.Config(config)}, &resp)
			if resp.Diagnostics.HasError() {
				t.Fatalf("reading password data source: %v", resp.Diagnostics)
			}
			var got passwordDataSourceModel
			if diags := resp.State.Get(ctx, &got); diags.HasError() {
				t.Fatalf("reading data source state: %v", diags)
			}
			assertPasswordLookupState(t, got, format)

			for _, path := range []string{
				"/resources/" + passwordLookupTestID + ".json",
				"/resource-types/" + passwordLookupTestTypeID + ".json",
				"/secrets/resource/" + passwordLookupTestID + ".json",
			} {
				if requests[path] != 1 {
					t.Errorf("expected one request to %s, got %d", path, requests[path])
				}
			}
		})
	}
}

func assertPasswordLookupState(t *testing.T, got passwordDataSourceModel, format string) {
	t.Helper()

	want := passwordDataSourceModel{
		ID:                 types.StringValue(passwordLookupTestID),
		Name:               types.StringValue(passwordLookupTestName),
		Description:        types.StringValue("Fixture description"),
		Username:           types.StringValue(passwordLookupTestUser),
		URI:                types.StringValue(passwordLookupTestURI),
		FolderParentID:     types.StringValue(passwordLookupTestFolder),
		MetadataTypeActual: types.StringValue(format),
		Password:           types.StringValue("fixture-password"),
	}
	if got != want {
		t.Errorf("unexpected data source state: got %+v, want %+v", got, want)
	}
}

func newPasswordLookupTestClient(t *testing.T, format string, requests map[string]int) *api.Client {
	t.Helper()

	key := passwordsTestPrivateKey(t)
	armoredKey, err := key.Armor()
	if err != nil {
		t.Fatalf("armoring fixture key: %v", err)
	}
	entry := api.Resource{
		ID:             passwordLookupTestID,
		ResourceTypeID: passwordLookupTestTypeID,
		FolderParentID: passwordLookupTestFolder,
	}
	resourceType := api.ResourceType{
		ID:         passwordLookupTestTypeID,
		Slug:       "password-and-description",
		Definition: json.RawMessage(`{"resource":{"type":"object"},"secret":{"type":"object"}}`),
	}
	var secret api.Secret
	client := newPasswordsTestClient(t, armoredKey, func(req *http.Request) (int, any) {
		requests[req.URL.Path]++
		switch req.Method + " " + req.URL.Path {
		case "GET /resources/" + passwordLookupTestID + ".json":
			return http.StatusOK, entry
		case "GET /resource-types/" + passwordLookupTestTypeID + ".json":
			return http.StatusOK, resourceType
		case "GET /secrets/resource/" + passwordLookupTestID + ".json":
			return http.StatusOK, secret
		default:
			t.Fatalf("unexpected request: %s %s", req.Method, req.URL.RequestURI())

			return 0, nil
		}
	})
	secret.Data, err = client.EncryptMessage(`{"password":"fixture-password","description":"Fixture description"}`)
	if err != nil {
		t.Fatalf("encrypting fixture secret: %v", err)
	}
	if format == "v4" {
		entry.Name, entry.Username, entry.URI = passwordLookupTestName, passwordLookupTestUser, passwordLookupTestURI

		return client
	}

	resourceType.Slug = "v5-default"
	entry.MetadataKeyType = api.MetadataKeyTypeUserKey
	metadata, err := json.Marshal(map[string]any{
		"name": passwordLookupTestName, "username": passwordLookupTestUser, "uris": []string{passwordLookupTestURI},
	})
	if err != nil {
		t.Fatalf("encoding fixture metadata: %v", err)
	}
	entry.Metadata, err = client.EncryptMetadataWithKeyType(key, entry.MetadataKeyType, string(metadata))
	if err != nil {
		t.Fatalf("encrypting fixture metadata: %v", err)
	}

	return client
}
