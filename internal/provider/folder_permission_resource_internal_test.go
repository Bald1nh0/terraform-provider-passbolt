package provider

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"terraform-provider-passbolt/tools"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/passbolt/go-passbolt/api"
)

const (
	folderPermissionTestFolderID = "1111aaaa-2222-bbbb-3333-cccc4444dddd"
	folderPermissionTestUsername = "operator@example.com"
	folderPermissionTestUserID   = "aaaa1111-bbbb-cccc-dddd-eeeeffff0000"
)

func TestFolderPermissionImport(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		id        string
		groupName string
		username  string
		wantError bool
	}{
		{id: folderPermissionTestFolderID + ":Developers", groupName: "Developers"},
		{id: folderPermissionTestFolderID + ":user:Operators", groupName: "user:Operators"},
		{
			id:       "user:" + folderPermissionTestFolderID + ":" + folderPermissionTestUsername,
			username: folderPermissionTestUsername,
		},
		{id: folderPermissionTestFolderID, wantError: true},
		{id: "user:" + folderPermissionTestFolderID + ":", wantError: true},
	} {
		t.Run(tc.id, func(t *testing.T) {
			t.Parallel()

			r := &folderPermissionResource{}
			resp := resource.ImportStateResponse{State: newFolderPermissionTestState(t, r)}
			r.ImportState(t.Context(), resource.ImportStateRequest{ID: tc.id}, &resp)
			if resp.Diagnostics.HasError() != tc.wantError {
				t.Fatalf("unexpected import diagnostics: %v", resp.Diagnostics)
			}
			if tc.wantError {
				return
			}

			var state folderPermissionModel
			if diags := resp.State.Get(t.Context(), &state); diags.HasError() {
				t.Fatalf("reading imported state: %v", diags)
			}
			if state.ID.ValueString() != tc.id || state.FolderID.ValueString() != folderPermissionTestFolderID ||
				state.GroupName.ValueString() != tc.groupName || state.Username.ValueString() != tc.username {
				t.Fatalf("unexpected imported state: %+v", state)
			}
		})
	}
}

func TestFolderPermissionUserLifecycle(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	r := &folderPermissionResource{client: newFolderPermissionTestClient(t)}
	state := newFolderPermissionTestState(t, r)
	model := folderPermissionModel{
		FolderID:   types.StringValue(folderPermissionTestFolderID),
		Username:   types.StringValue(folderPermissionTestUsername),
		Permission: types.StringValue("read"),
	}
	plan := tfsdk.Plan(state)
	if diags := plan.Set(ctx, &model); diags.HasError() {
		t.Fatalf("setting create plan: %v", diags)
	}

	create := resource.CreateResponse{State: state}
	r.Create(ctx, resource.CreateRequest{Plan: plan}, &create)
	r.Create(ctx, resource.CreateRequest{Plan: plan}, &create)
	if create.Diagnostics.HasError() {
		t.Fatalf("creating or retrying user grant: %v", create.Diagnostics)
	}
	checkFolderPermissionTestState(t, create.State, "read")

	model.Permission = types.StringValue("update")
	if diags := plan.Set(ctx, &model); diags.HasError() {
		t.Fatalf("setting update plan: %v", diags)
	}
	update := resource.UpdateResponse{State: create.State}
	r.Update(ctx, resource.UpdateRequest{Plan: plan, State: create.State}, &update)
	if update.Diagnostics.HasError() {
		t.Fatalf("updating user grant: %v", update.Diagnostics)
	}

	read := resource.ReadResponse{State: update.State}
	r.Read(ctx, resource.ReadRequest{State: update.State}, &read)
	if read.Diagnostics.HasError() {
		t.Fatalf("reading user grant: %v", read.Diagnostics)
	}
	checkFolderPermissionTestState(t, read.State, "update")

	for range 2 {
		revoke := resource.DeleteResponse{State: update.State}
		r.Delete(ctx, resource.DeleteRequest{State: update.State}, &revoke)
		if revoke.Diagnostics.HasError() {
			t.Fatalf("revoking user grant: %v", revoke.Diagnostics)
		}
	}

	r.Read(ctx, resource.ReadRequest{State: update.State}, &read)
	if read.Diagnostics.HasError() || !read.State.Raw.IsNull() {
		t.Fatalf("expected revoked grant removed from state, got %v (%v)", read.State.Raw, read.Diagnostics)
	}
}

func newFolderPermissionTestState(t *testing.T, r *folderPermissionResource) tfsdk.State {
	t.Helper()

	var response resource.SchemaResponse
	r.Schema(t.Context(), resource.SchemaRequest{}, &response)

	return tfsdk.State{
		Schema: response.Schema,
		Raw:    tftypes.NewValue(response.Schema.Type().TerraformType(t.Context()), nil),
	}
}

func checkFolderPermissionTestState(t *testing.T, state tfsdk.State, permission string) {
	t.Helper()

	var model folderPermissionModel
	if diags := state.Get(t.Context(), &model); diags.HasError() {
		t.Fatalf("reading Terraform state: %v", diags)
	}
	wantID := "user:" + folderPermissionTestFolderID + ":" + folderPermissionTestUsername
	if model.ID.ValueString() != wantID || model.Permission.ValueString() != permission ||
		model.Username.ValueString() != folderPermissionTestUsername || !model.GroupName.IsNull() {
		t.Fatalf("unexpected user grant state: %+v", model)
	}
}

func newFolderPermissionTestClient(t *testing.T) *tools.PassboltClient {
	t.Helper()

	httpClient := &http.Client{Transport: &folderPermissionTestAPI{t: t}}
	client, err := api.NewClient(httpClient, "", "https://passbolt.test", "", "")
	if err != nil {
		t.Fatalf("creating test client: %v", err)
	}

	return &tools.PassboltClient{Client: client}
}

type folderPermissionTestAPI struct {
	t         *testing.T
	userGrant *api.Permission
}

func (s *folderPermissionTestAPI) RoundTrip(req *http.Request) (*http.Response, error) {
	var response any

	switch req.Method + " " + req.URL.Path {
	case "GET /users.json":
		if req.URL.Query().Get("filter[search]") != folderPermissionTestUsername {
			s.t.Fatalf("unexpected user lookup: %s", req.URL.RawQuery)
		}
		response = []api.User{{ID: folderPermissionTestUserID, Username: folderPermissionTestUsername, Active: true}}
	case "GET /folders/" + folderPermissionTestFolderID + ".json":
		if req.URL.Query().Get("contain[permissions]") != "true" {
			s.t.Fatalf("missing folder permission query: %s", req.URL.RawQuery)
		}
		response = s.folder()
	case "PUT /share/folder/" + folderPermissionTestFolderID + ".json":
		s.changePermission(req.Body)
	default:
		s.t.Fatalf("unexpected request: %s %s", req.Method, req.URL.Path)
	}

	body, err := json.Marshal(map[string]any{
		"header": api.APIHeader{Status: "success", Code: http.StatusOK},
		"body":   response,
	})
	if err != nil {
		return nil, err
	}

	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(body)), Request: req}, nil
}

func (s *folderPermissionTestAPI) folder() api.Folder {
	folder := api.Folder{
		ID: folderPermissionTestFolderID,
		Permissions: []api.Permission{{
			ACO:           "Folder",
			ACOForeignKey: folderPermissionTestFolderID,
			ARO:           "Group",
			AROForeignKey: folderPermissionTestUserID,
			Type:          15,
		}},
	}
	if s.userGrant != nil {
		folder.Permissions = append(folder.Permissions, *s.userGrant)
	}

	return folder
}

func (s *folderPermissionTestAPI) changePermission(body io.Reader) {
	s.t.Helper()

	var changes api.Folder
	if err := json.NewDecoder(body).Decode(&changes); err != nil {
		s.t.Fatalf("decoding folder share request: %v", err)
	}

	const grantID = "user-grant"
	want := api.Permission{
		ACO:           "Folder",
		ACOForeignKey: folderPermissionTestFolderID,
		ARO:           "User",
		AROForeignKey: folderPermissionTestUserID,
	}
	switch {
	case s.userGrant == nil:
		want.IsNew, want.Type = true, 1
	case s.userGrant.Type == 1:
		want.ID, want.Type = grantID, 7
	default:
		want.ID, want.Type, want.Delete = grantID, 7, true
	}

	if len(changes.Permissions) != 1 || changes.Permissions[0] != want {
		s.t.Fatalf("expected permission change %+v, got %+v", want, changes.Permissions)
	}
	if want.Delete {
		s.userGrant = nil

		return
	}

	want.ID, want.IsNew = grantID, false
	s.userGrant = &want
}
