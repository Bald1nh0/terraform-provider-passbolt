// Package provider implements Terraform resources for Passbolt.
package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"terraform-provider-passbolt/tools"

	"github.com/hashicorp/terraform-plugin-framework-validators/resourcevalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/passbolt/go-passbolt/api"
	"github.com/passbolt/go-passbolt/helper"
)

// Ensure implementation
var (
	_ resource.Resource                     = &folderPermissionResource{}
	_ resource.ResourceWithConfigure        = &folderPermissionResource{}
	_ resource.ResourceWithConfigValidators = &folderPermissionResource{}
	_ resource.ResourceWithImportState      = &folderPermissionResource{}
)

const folderPermissionUserIDPrefix = "user:"

// NewFolderPermissionResource returns a Terraform resource for managing Passbolt folder permissions.
func NewFolderPermissionResource() resource.Resource {
	return &folderPermissionResource{}
}

type folderPermissionResource struct {
	client *tools.PassboltClient
}

type folderPermissionModel struct {
	ID         types.String `tfsdk:"id"`
	FolderID   types.String `tfsdk:"folder_id"`
	GroupName  types.String `tfsdk:"group_name"`
	Username   types.String `tfsdk:"username"`
	Permission types.String `tfsdk:"permission"` // "read", "update", "delete", "owner"
}

type folderPermissionTarget struct {
	aro string
	id  string
}

// Configure configures the folder permission resource.
func (r *folderPermissionResource) Configure(
	_ context.Context,
	req resource.ConfigureRequest,
	resp *resource.ConfigureResponse,
) {
	if req.ProviderData == nil {
		return
	}
	client, ok := req.ProviderData.(*tools.PassboltClient)
	if !ok {
		resp.Diagnostics.AddError(
			"Unexpected Data Source Configure Type",
			fmt.Sprintf("Expected *PassboltClient, got: %T.", req.ProviderData))

		return
	}
	r.client = client
}

func (r *folderPermissionResource) ImportState(
	ctx context.Context,
	req resource.ImportStateRequest,
	resp *resource.ImportStateResponse,
) {
	value, isUser := strings.CutPrefix(req.ID, folderPermissionUserIDPrefix)
	folderID, name, ok := strings.Cut(value, ":")
	if !ok || folderID == "" || name == "" {
		resp.Diagnostics.AddError("Invalid import ID format",
			"Expected <folder_id>:<group_name> or user:<folder_id>:<username>.")

		return
	}

	state := folderPermissionModel{
		ID:       types.StringValue(req.ID),
		FolderID: types.StringValue(folderID),
	}
	if isUser {
		state.Username = types.StringValue(name)
	} else {
		state.GroupName = types.StringValue(name)
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Metadata for resource
func (r *folderPermissionResource) Metadata(
	_ context.Context,
	req resource.MetadataRequest,
	resp *resource.MetadataResponse,
) {
	resp.TypeName = req.ProviderTypeName + "_folder_permission"
}

func (r *folderPermissionResource) ConfigValidators(_ context.Context) []resource.ConfigValidator {
	return []resource.ConfigValidator{
		resourcevalidator.ExactlyOneOf(path.MatchRoot("group_name"), path.MatchRoot("username")),
	}
}

// Schema
func (r *folderPermissionResource) Schema(
	_ context.Context,
	_ resource.SchemaRequest,
	resp *resource.SchemaResponse,
) {
	resp.Schema = schema.Schema{
		Description: "Grants a Passbolt group or user permission to access a specific folder. " +
			"To revoke the grant, remove this resource from your configuration.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed: true,
				Description: "Internal resource ID in the format `folder_id:group_name` for groups or " +
					"`user:folder_id:username` for users.",
			},
			"folder_id": schema.StringAttribute{
				Required:    true,
				Description: "The UUID of the Passbolt folder to be shared. This folder must already exist.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"group_name": schema.StringAttribute{
				Optional: true,
				Description: "The name of an existing Passbolt group to grant access to. " +
					"Exactly one of `group_name` or `username` must be set.",
				Validators:    []validator.String{stringvalidator.LengthAtLeast(1)},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"username": schema.StringAttribute{
				Optional: true,
				Description: "The exact username/email address of an active Passbolt user to grant access to. " +
					"Exactly one of `group_name` or `username` must be set.",
				Validators:    []validator.String{stringvalidator.LengthAtLeast(1)},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"permission": schema.StringAttribute{
				Required: true,
				Description: "Level of access to grant. Must be one of: `read`, `update`, `owner`, or `delete`.\n" +
					"	- `read`: read-only access\n" +
					"	- `update`: ability to edit contents\n" +
					"	- `owner`: full control (admin rights)\n" +
					"	- `delete`: used internally to revoke permissions (not typically used manually)",
			},
		},
	}
}

// Create
func (r *folderPermissionResource) Create(
	ctx context.Context,
	req resource.CreateRequest,
	resp *resource.CreateResponse,
) {
	var plan folderPermissionModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if err := r.applyPermission(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Cannot share folder", err.Error())

		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *folderPermissionResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state folderPermissionModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	permissions, err := r.getFolderPermissions(ctx, state.FolderID.ValueString())
	if err != nil {
		if isFolderPermissionNotFound(err) {
			resp.State.RemoveResource(ctx)
		} else {
			resp.Diagnostics.AddError("Cannot read folder permission", err.Error())
		}

		return
	}

	target, err := r.resolveTarget(ctx, state, true)
	if err != nil {
		if isPassboltUserNotFound(err) {
			resp.State.RemoveResource(ctx)
		} else {
			resp.Diagnostics.AddError("Cannot resolve folder permission target", err.Error())
		}

		return
	}

	permission := findFolderPermission(permissions, target)
	if permission == nil {
		resp.State.RemoveResource(ctx)

		return
	}

	state.Permission = types.StringValue(permissionIntToString(permission.Type))
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *folderPermissionResource) Update(
	ctx context.Context,
	req resource.UpdateRequest,
	resp *resource.UpdateResponse,
) {
	var plan folderPermissionModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if err := r.applyPermission(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Cannot update folder permission", err.Error())

		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Delete (revoke sharing)
func (r *folderPermissionResource) Delete(
	ctx context.Context,
	req resource.DeleteRequest,
	resp *resource.DeleteResponse,
) {
	var state folderPermissionModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	folderID := state.FolderID.ValueString()
	permissions, err := r.getFolderPermissions(ctx, folderID)
	if err != nil {
		if !isFolderPermissionNotFound(err) {
			resp.Diagnostics.AddError("Cannot read folder permission", err.Error())
		}

		return
	}

	target, err := r.resolveTarget(ctx, state, true)
	if err != nil {
		if !isPassboltUserNotFound(err) {
			resp.Diagnostics.AddError("Cannot resolve folder permission target", err.Error())
		}

		return
	}

	if err := r.changePermission(ctx, folderID, permissions, target, -1); err != nil && !isFolderPermissionNotFound(err) {
		resp.Diagnostics.AddError("Cannot revoke folder permission", err.Error())
	}
}

func (r *folderPermissionResource) applyPermission(ctx context.Context, plan *folderPermissionModel) error {
	permissionType, err := permissionStringToInt(plan.Permission.ValueString())
	if err != nil {
		return err
	}

	target, err := r.resolveTarget(ctx, *plan, permissionType == -1)
	if err != nil {
		return fmt.Errorf("resolving folder permission target: %w", err)
	}

	folderID := plan.FolderID.ValueString()
	permissions, err := r.getFolderPermissions(ctx, folderID)
	if err != nil {
		return err
	}

	if err := r.changePermission(ctx, folderID, permissions, target, permissionType); err != nil {
		return err
	}

	if username := plan.Username.ValueString(); username != "" {
		plan.ID = types.StringValue(folderPermissionUserIDPrefix + folderID + ":" + username)
	} else {
		plan.ID = types.StringValue(folderID + ":" + plan.GroupName.ValueString())
	}

	return nil
}

func (r *folderPermissionResource) resolveTarget(
	ctx context.Context,
	model folderPermissionModel,
	includeInactive bool,
) (folderPermissionTarget, error) {
	groupName, username := model.GroupName.ValueString(), model.Username.ValueString()
	if (groupName == "") == (username == "") {
		return folderPermissionTarget{}, errors.New("exactly one of group_name or username must be set")
	}

	if groupName != "" {
		groupID, err := getgroupIDByName(ctx, r.client, groupName)

		return folderPermissionTarget{aro: "Group", id: groupID}, err
	}

	user, err := getUserByUsername(ctx, r.client, username, includeInactive)
	if err != nil {
		return folderPermissionTarget{}, err
	}

	return folderPermissionTarget{aro: "User", id: user.ID}, nil
}

func (r *folderPermissionResource) getFolderPermissions(
	ctx context.Context,
	folderID string,
) ([]api.Permission, error) {
	folder, err := r.client.Client.GetFolder(ctx, folderID, &api.GetFolderOptions{ContainPermissions: true})
	if err != nil {
		return nil, fmt.Errorf("getting folder permissions: %w", err)
	}

	return folder.Permissions, nil
}

func (r *folderPermissionResource) changePermission(
	ctx context.Context,
	folderID string,
	permissions []api.Permission,
	target folderPermissionTarget,
	permissionType int,
) error {
	current := findFolderPermission(permissions, target)
	if (current == nil && permissionType == -1) || (current != nil && current.Type == permissionType) {
		return nil
	}

	changes, err := helper.GeneratePermissionChanges(permissions, []helper.ShareOperation{{
		Type:  permissionType,
		ARO:   target.aro,
		AROID: target.id,
	}})
	if err != nil {
		return fmt.Errorf("generating folder permission changes: %w", err)
	}

	return r.client.Client.ShareFolder(ctx, folderID, changes)
}

func findFolderPermission(permissions []api.Permission, target folderPermissionTarget) *api.Permission {
	for i := range permissions {
		if permissions[i].ARO == target.aro && permissions[i].AROForeignKey == target.id {
			return &permissions[i]
		}
	}

	return nil
}

func isFolderPermissionNotFound(err error) bool {
	var apiErr *api.APIError

	return errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusNotFound
}

func permissionIntToString(perm int) string {
	switch perm {
	case 1:
		return "read"
	case 7:
		return "update"
	case 15:
		return "owner"
	case -1:
		return "delete"
	default:
		return "unknown"
	}
}

// ----------------- Helpers ------------------

var (
	errGroupNotFound     = errors.New("group not found")
	errInvalidPermission = errors.New("invalid permission")
)

func getgroupIDByName(ctx context.Context, client *tools.PassboltClient, groupName string) (string, error) {
	groups, err := client.Client.GetGroups(ctx, nil)
	if err != nil {
		return "", fmt.Errorf("failed to get groups: %w", err)
	}
	for _, group := range groups {
		if group.Name == groupName {
			return group.ID, nil
		}
	}

	return "", fmt.Errorf("%w: %q", errGroupNotFound, groupName)
}

func permissionStringToInt(perm string) (int, error) {
	switch perm {
	case "read":
		return 1, nil
	case "update":
		return 7, nil
	case "owner":
		return 15, nil
	case "delete":
		return -1, nil
	}

	return 0, fmt.Errorf("%w: %q (must be read, update, owner, delete)", errInvalidPermission, perm)
}
