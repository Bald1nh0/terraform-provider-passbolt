package provider

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"terraform-provider-passbolt/tools"

	"github.com/ProtonMail/gopenpgp/v3/crypto"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/passbolt/go-passbolt/api"
)

const (
	passwordsTestFolderID = "aaaaaaaa-1111-4444-8888-aaaaaaaabbbb"
	passwordsTestTypeID   = "bbbbbbbb-2222-4444-8888-aaaaaaaabbbb"
)

func TestPasswordsDataSourceListsEntries(t *testing.T) {
	t.Parallel()

	const otherFolderID = "aaaaaaaa-1111-4444-8888-aaaaaaaacccc"
	direct := listedPassword("c", "Direct", passwordsTestFolderID)
	nested := listedPassword("b", "Nested", otherFolderID)
	root := listedPassword("a", "Root", "")
	resources := []api.Resource{
		{ID: "c", Name: "Direct", FolderParentID: passwordsTestFolderID},
		{ID: "b", Name: "Nested", FolderParentID: otherFolderID},
		{ID: "deleted", Name: "Deleted", FolderParentID: passwordsTestFolderID, Deleted: true},
		{ID: "a", Name: "Root", Secrets: []api.Secret{{Data: "unused-secret-fixture"}}},
	}

	for _, tc := range []struct {
		name     string
		folderID types.String
		query    string
		want     []passwordListEntry
	}{
		{
			name: "unfiltered and sorted",
			want: []passwordListEntry{root, nested, direct},
		},
		{
			name:     "direct folder only",
			folderID: types.StringValue(strings.ToUpper(passwordsTestFolderID)),
			query:    url.Values{"filter[has-parent][]": {passwordsTestFolderID}}.Encode(),
			want:     []passwordListEntry{direct},
		},
		{
			name:     "no matching entries",
			folderID: types.StringValue("aaaaaaaa-1111-4444-8888-aaaaaaaadddd"),
			query:    url.Values{"filter[has-parent][]": {"aaaaaaaa-1111-4444-8888-aaaaaaaadddd"}}.Encode(),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			client := newPasswordsTestClient(t, "", func(req *http.Request) (int, any) {
				if req.Method != http.MethodGet || req.URL.Path != "/resources.json" || req.URL.RawQuery != tc.query {
					t.Fatalf("unexpected request: %s %s", req.Method, req.URL.RequestURI())
				}

				return http.StatusOK, resources
			})
			resp := readPasswordsTestData(t, client, tc.folderID)
			assertListedPasswords(t, resp, tc.want)
		})
	}
}

func TestPasswordsDataSourceV5Metadata(t *testing.T) {
	t.Parallel()

	const unsupportedTypeID = "bbbbbbbb-2222-4444-8888-aaaaaaaacccc"

	privateKey := passwordsTestPrivateKey(t)
	armoredKey, err := privateKey.Armor()
	if err != nil {
		t.Fatalf("armoring fixture key: %v", err)
	}

	var resources []api.Resource
	var sharedMetadataKey api.MetadataKey
	resourceTypeLookups := 0
	client := newPasswordsTestClient(t, armoredKey, func(req *http.Request) (int, any) {
		switch req.URL.Path {
		case "/resources.json":
			return http.StatusOK, resources
		case "/resource-types.json":
			resourceTypeLookups++

			return http.StatusOK, []api.ResourceType{
				passwordsTestResourceType(),
				{ID: unsupportedTypeID, Slug: "fixture-unbundled-type"},
			}
		case "/metadata/keys.json":
			return http.StatusOK, []api.MetadataKey{sharedMetadataKey}
		default:
			t.Fatalf("unexpected request: %s", req.URL.RequestURI())

			return 0, nil
		}
	})

	sharedKey := passwordsTestPrivateKey(t)
	sharedMetadataKey = passwordsTestSharedMetadataKey(t, client, sharedKey)
	shared := encryptedPasswordFixture(t, client, sharedKey, api.MetadataKeyTypeSharedKey, "b", "V5 shared entry")
	shared.MetadataKeyID = sharedMetadataKey.ID
	unsupported := encryptedPasswordFixture(t, client, privateKey, api.MetadataKeyTypeUserKey, "c", "Unbundled entry")
	unsupported.ResourceTypeID = unsupportedTypeID
	resources = []api.Resource{
		shared,
		unsupported,
		encryptedPasswordFixture(t, client, privateKey, api.MetadataKeyTypeUserKey, "a", "V5 entry"),
	}

	resp := readPasswordsTestData(t, client, types.StringNull())
	assertListedPasswords(t, resp, []passwordListEntry{
		listedPassword("a", "V5 entry", passwordsTestFolderID),
		listedPassword("b", "V5 shared entry", passwordsTestFolderID),
		{ID: types.StringValue("c"), Name: types.StringNull(), FolderParentID: types.StringValue(passwordsTestFolderID)},
	})
	if resourceTypeLookups != 1 || resp.Diagnostics.WarningsCount() != 1 {
		t.Fatalf("expected one type lookup and one warning, got %d lookups and %v", resourceTypeLookups, resp.Diagnostics)
	}

	resources[0].Metadata = "invalid encrypted metadata"
	resp = readPasswordsTestData(t, client, types.StringNull())
	if !resp.Diagnostics.HasError() || !resp.State.Raw.IsNull() {
		t.Fatalf("expected corrupt metadata to fail the read, got %v", resp.Diagnostics)
	}
}

func passwordsTestPrivateKey(t *testing.T) *crypto.Key {
	t.Helper()

	key, err := crypto.PGP().KeyGeneration().AddUserId("Fixture", "fixture@example.com").New().GenerateKey()
	if err != nil {
		t.Fatalf("generating fixture key: %v", err)
	}
	t.Cleanup(func() { key.ClearPrivateParams() })

	return key
}

func passwordsTestSharedMetadataKey(t *testing.T, client *api.Client, key *crypto.Key) api.MetadataKey {
	t.Helper()

	armoredKey, err := key.Armor()
	if err != nil {
		t.Fatalf("armoring shared fixture key: %v", err)
	}
	payload, err := json.Marshal(api.MetadataPrivateKeyData{ArmoredKey: armoredKey})
	if err != nil {
		t.Fatalf("encoding shared fixture key: %v", err)
	}
	encrypted, err := client.EncryptMessage(string(payload))
	if err != nil {
		t.Fatalf("encrypting shared fixture key: %v", err)
	}
	userID := client.GetUserID()

	return api.MetadataKey{
		ID:                  "cccccccc-3333-4444-8888-aaaaaaaabbbb",
		MetadataPrivateKeys: []api.MetadataPrivateKey{{UserID: &userID, Data: encrypted}},
	}
}

func encryptedPasswordFixture(
	t *testing.T, client *api.Client, key *crypto.Key, keyType api.MetadataKeyType, id, name string,
) api.Resource {
	t.Helper()

	payload, err := json.Marshal(map[string]string{"name": name})
	if err != nil {
		t.Fatalf("encoding fixture metadata: %v", err)
	}
	encrypted, err := client.EncryptMetadataWithKeyType(key, keyType, string(payload))
	if err != nil {
		t.Fatalf("encrypting fixture metadata: %v", err)
	}

	return api.Resource{
		ID:              id,
		FolderParentID:  passwordsTestFolderID,
		Metadata:        encrypted,
		MetadataKeyType: keyType,
		ResourceTypeID:  passwordsTestTypeID,
	}
}

func TestPasswordsDataSourceMetadataKeyUnavailable(t *testing.T) {
	t.Parallel()

	const keyID = "cccccccc-3333-4444-8888-aaaaaaaabbbb"
	for _, tc := range []struct {
		name string
		keys []api.MetadataKey
	}{
		{name: "missing key", keys: []api.MetadataKey{}},
		{name: "key without private material", keys: []api.MetadataKey{{ID: keyID}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			client := newPasswordsTestClient(t, "", func(req *http.Request) (int, any) {
				switch req.URL.Path {
				case "/resources.json":
					return http.StatusOK, []api.Resource{
						{
							ID:              "encrypted",
							FolderParentID:  passwordsTestFolderID,
							Metadata:        "encrypted metadata",
							MetadataKeyID:   keyID,
							MetadataKeyType: api.MetadataKeyTypeSharedKey,
							ResourceTypeID:  passwordsTestTypeID,
						},
						{ID: "legacy", Name: "Available"},
					}
				case "/resource-types.json":
					return http.StatusOK, []api.ResourceType{passwordsTestResourceType()}
				case "/metadata/keys.json":
					return http.StatusOK, tc.keys
				default:
					t.Fatalf("unexpected request: %s", req.URL.RequestURI())

					return 0, nil
				}
			})
			resp := readPasswordsTestData(t, client, types.StringNull())
			assertListedPasswords(t, resp, []passwordListEntry{
				{
					ID:             types.StringValue("encrypted"),
					Name:           types.StringNull(),
					FolderParentID: types.StringValue(passwordsTestFolderID),
				},
				listedPassword("legacy", "Available", ""),
			})
			if resp.Diagnostics.WarningsCount() != 1 {
				t.Fatalf("expected a missing metadata key warning, got %v", resp.Diagnostics)
			}
		})
	}
}

func TestPasswordsDataSourceAPIError(t *testing.T) {
	t.Parallel()

	for _, failedPath := range []string{"/resources.json", "/resource-types.json", "/metadata/keys.json"} {
		t.Run(failedPath, func(t *testing.T) {
			t.Parallel()

			client := newPasswordsTestClient(t, "", func(req *http.Request) (int, any) {
				if req.URL.Path == failedPath {
					return http.StatusServiceUnavailable, nil
				}
				switch req.URL.Path {
				case "/resources.json":
					return http.StatusOK, []api.Resource{{
						ID:              "encrypted",
						Metadata:        "encrypted metadata",
						MetadataKeyType: api.MetadataKeyTypeSharedKey,
						ResourceTypeID:  passwordsTestTypeID,
					}}
				case "/resource-types.json":
					return http.StatusOK, []api.ResourceType{passwordsTestResourceType()}
				default:
					t.Fatalf("unexpected request: %s", req.URL.RequestURI())

					return 0, nil
				}
			})
			resp := readPasswordsTestData(t, client, types.StringNull())
			if !resp.Diagnostics.HasError() || !resp.State.Raw.IsNull() {
				t.Fatalf("expected the API error to fail the read, got %v", resp.Diagnostics)
			}
		})
	}
}

func listedPassword(id, name, folderID string) passwordListEntry {
	return passwordListEntry{
		ID:             types.StringValue(id),
		Name:           types.StringValue(name),
		FolderParentID: types.StringValue(folderID),
	}
}

func passwordsTestResourceType() api.ResourceType {
	const definition = `{
		"resource": {"type":"object","required":["name"],"properties":{"name":{"type":"string"}}}
	}`

	return api.ResourceType{
		ID:         passwordsTestTypeID,
		Slug:       "v5-default",
		Definition: json.RawMessage(definition),
	}
}

func readPasswordsTestData(t *testing.T, client *api.Client, folderID types.String) datasource.ReadResponse {
	t.Helper()

	ctx := t.Context()
	source := &passwordsDataSource{client: &tools.PassboltClient{Client: client}}
	var schemaResponse datasource.SchemaResponse
	source.Schema(ctx, datasource.SchemaRequest{}, &schemaResponse)
	state := tfsdk.State{
		Schema: schemaResponse.Schema,
		Raw:    tftypes.NewValue(schemaResponse.Schema.Type().TerraformType(ctx), nil),
	}
	config := state
	if diags := config.Set(ctx, &passwordsDataSourceModel{FolderID: folderID}); diags.HasError() {
		t.Fatalf("setting data source configuration: %v", diags)
	}

	resp := datasource.ReadResponse{State: state}
	source.Read(ctx, datasource.ReadRequest{Config: tfsdk.Config(config)}, &resp)

	return resp
}

func assertListedPasswords(t *testing.T, resp datasource.ReadResponse, want []passwordListEntry) {
	t.Helper()

	if resp.Diagnostics.HasError() {
		t.Fatalf("reading data source: %v", resp.Diagnostics)
	}

	var passwords types.List
	if diags := resp.State.GetAttribute(t.Context(), path.Root("passwords"), &passwords); diags.HasError() {
		t.Fatalf("reading list from state: %v", diags)
	}
	if passwords.IsNull() {
		t.Fatal("expected a non-null list")
	}

	var got []passwordListEntry
	if diags := passwords.ElementsAs(t.Context(), &got, false); diags.HasError() {
		t.Fatalf("reading entries: %v", diags)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("unexpected entries: got %+v, want %+v", got, want)
	}
}

type passwordsTestTransport func(*http.Request) (*http.Response, error)

func (f passwordsTestTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func newPasswordsTestClient(t *testing.T, privateKey string, handle func(*http.Request) (int, any)) *api.Client {
	t.Helper()

	transport := passwordsTestTransport(func(req *http.Request) (*http.Response, error) {
		code, body := handle(req)
		header := api.APIHeader{Status: "success", Code: code}
		if code >= http.StatusBadRequest {
			header.Status = "error"
			header.Message = "fixture request failed"
		}

		encoded, err := json.Marshal(map[string]any{"header": header, "body": body})
		if err != nil {
			return nil, err
		}

		return &http.Response{StatusCode: code, Body: io.NopCloser(bytes.NewReader(encoded)), Request: req}, nil
	})
	client, err := api.NewClient(&http.Client{Transport: transport}, "", "https://passbolt.test", privateKey, "")
	if err != nil {
		t.Fatalf("creating test client: %v", err)
	}

	return client
}
