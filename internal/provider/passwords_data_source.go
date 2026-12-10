package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"terraform-provider-passbolt/tools"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/passbolt/go-passbolt/api"
	"github.com/passbolt/go-passbolt/helper"
)

var (
	_ datasource.DataSource              = &passwordsDataSource{}
	_ datasource.DataSourceWithConfigure = &passwordsDataSource{}
)

var folderUUIDPattern = regexp.MustCompile(`(?i)^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

// NewPasswordsDataSource lists metadata for accessible Passbolt resources.
func NewPasswordsDataSource() datasource.DataSource {
	return &passwordsDataSource{}
}

type passwordsDataSource struct {
	client *tools.PassboltClient
}

type passwordsDataSourceModel struct {
	FolderID  types.String        `tfsdk:"folder_id"`
	Passwords []passwordListEntry `tfsdk:"passwords"`
}

type passwordListEntry struct {
	ID             types.String `tfsdk:"id"`
	Name           types.String `tfsdk:"name"`
	FolderParentID types.String `tfsdk:"folder_parent_id"`
}

func (d *passwordsDataSource) Configure(
	_ context.Context,
	req datasource.ConfigureRequest,
	resp *datasource.ConfigureResponse,
) {
	if req.ProviderData == nil {
		return
	}

	client, ok := req.ProviderData.(*tools.PassboltClient)
	if !ok {
		resp.Diagnostics.AddError("Unexpected Data Source Configure Type",
			fmt.Sprintf("Expected *PassboltClient, got %T.", req.ProviderData))

		return
	}

	d.client = client
}

func (d *passwordsDataSource) Metadata(
	_ context.Context,
	req datasource.MetadataRequest,
	resp *datasource.MetadataResponse,
) {
	resp.TypeName = req.ProviderTypeName + "_passwords"
}

func (d *passwordsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "List metadata for Passbolt resources accessible to the authenticated user. " +
			"Use `passbolt_password` to retrieve an individual secret value by ID.",
		Attributes: map[string]schema.Attribute{
			"folder_id": schema.StringAttribute{
				Optional: true,
				Description: "Parent folder UUID. Omit to list resources across all folders and at the root. " +
					"Set to list only resources directly in the specified folder.",
				Validators: []validator.String{
					stringvalidator.RegexMatches(folderUUIDPattern, "must be a valid folder UUID"),
				},
			},
			"passwords": schema.ListNestedAttribute{
				Computed:    true,
				Description: "Resource metadata sorted by resource UUID. An empty result is returned as an empty list.",
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"id": schema.StringAttribute{
							Computed:    true,
							Description: "UUID of the Passbolt resource.",
						},
						"name": schema.StringAttribute{
							Computed: true,
							Description: "Resource name. Null when the encrypted metadata key is unavailable " +
								"or the resource type is unsupported by the SDK.",
						},
						"folder_parent_id": schema.StringAttribute{
							Computed:    true,
							Description: "UUID of the parent folder, or an empty string for a resource at the root.",
						},
					},
				},
			},
		},
	}
}

func (d *passwordsDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var state passwordsDataSourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	folderID := strings.ToLower(state.FolderID.ValueString())
	options := &api.GetResourcesOptions{}
	if folderID != "" {
		options.FilterHasParent = []string{folderID}
	}

	resources, err := d.client.Client.GetResources(ctx, options)
	if err != nil {
		resp.Diagnostics.AddError("Cannot list Passbolt resources", err.Error())

		return
	}

	entries, diagnostics := d.readEntries(ctx, resources, folderID)
	resp.Diagnostics.Append(diagnostics...)
	if resp.Diagnostics.HasError() {
		return
	}

	state.Passwords = entries
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (d *passwordsDataSource) readEntries(
	ctx context.Context,
	resources []api.Resource,
	folderID string,
) ([]passwordListEntry, diag.Diagnostics) {
	var diagnostics diag.Diagnostics
	entries := make([]passwordListEntry, 0, len(resources))
	for i := range resources {
		item := &resources[i]
		if item.Deleted || (folderID != "" && !strings.EqualFold(item.FolderParentID, folderID)) {
			continue
		}

		name, err := d.resourceName(ctx, item)
		switch {
		case errors.Is(err, api.ErrMetadataKeyNotFound), errors.Is(err, api.ErrNoMetadataPrivateKey):
			diagnostics.AddWarning("Passbolt resource name unavailable",
				fmt.Sprintf("Metadata key unavailable for resource %s. The name is null.", item.ID))
		case errors.Is(err, helper.ErrUnsupportedResourceType):
			diagnostics.AddWarning("Passbolt resource name unavailable",
				fmt.Sprintf("Resource %s uses a resource type unsupported by the SDK. The name is null.", item.ID))
		case err != nil:
			diagnostics.AddError("Cannot read Passbolt resource name", fmt.Sprintf("Resource %s: %s", item.ID, err))

			return nil, diagnostics
		}

		entries = append(entries, passwordListEntry{
			ID:             types.StringValue(item.ID),
			Name:           name,
			FolderParentID: types.StringValue(item.FolderParentID),
		})
	}

	slices.SortFunc(entries, func(a, b passwordListEntry) int {
		return strings.Compare(a.ID.ValueString(), b.ID.ValueString())
	})

	return entries, diagnostics
}

func (d *passwordsDataSource) resourceName(ctx context.Context, item *api.Resource) (types.String, error) {
	if item.Metadata == "" {
		return types.StringValue(item.Name), nil
	}

	client := d.client.Client
	resourceType, err := client.GetResourceTypeCached(ctx, item.ResourceTypeID)
	if err != nil {
		return types.StringNull(), fmt.Errorf("getting resource type: %w", err)
	}

	metadata, err := helper.GetResourceMetadata(ctx, client, item, resourceType)
	if err != nil {
		return types.StringNull(), err
	}

	var decoded struct {
		Name *string `json:"name"`
	}
	if err := json.Unmarshal([]byte(metadata), &decoded); err != nil {
		return types.StringNull(), fmt.Errorf("decoding resource name: %w", err)
	}

	return types.StringPointerValue(decoded.Name), nil
}
