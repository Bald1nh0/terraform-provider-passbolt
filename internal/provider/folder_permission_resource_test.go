package provider_test

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/passbolt/go-passbolt/api"
)

func TestAccFolderPermissionResource_basic(t *testing.T) {
	t.Parallel()

	requireAcceptanceEnv(t, "PASSBOLT_BASE_URL", "PASSBOLT_PRIVATE_KEY", "PASSBOLT_PASSPHRASE", "PASSBOLT_MANAGER_ID")

	baseURL := os.Getenv("PASSBOLT_BASE_URL")
	privateKey := os.Getenv("PASSBOLT_PRIVATE_KEY")
	passphrase := os.Getenv("PASSBOLT_PASSPHRASE")
	managerID := os.Getenv("PASSBOLT_MANAGER_ID")
	suffix := testAccSuffix()
	groupName := testAccName("test-perm-group", suffix)
	folderName := testAccName("shared-folder", suffix)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProviderFactories,
		Steps: []resource.TestStep{
			testStepCreatePermissionWithGroup(baseURL, privateKey, passphrase, managerID, groupName, folderName, "read"),
			testStepNoDriftPermissionWithGroup(baseURL, privateKey, passphrase, managerID, groupName, folderName, "read"),
			testStepUpdatePermissionWithGroup(baseURL, privateKey, passphrase, managerID, groupName, folderName, "owner"),
			{
				ResourceName:      "passbolt_folder_permission.perm",
				ImportState:       true,
				ImportStateVerify: true,
			},
		},
	})
}

func TestAccFolderPermissionResource_user(t *testing.T) {
	t.Parallel()

	requireAcceptanceEnv(t, "PASSBOLT_BASE_URL", "PASSBOLT_PRIVATE_KEY", "PASSBOLT_PASSPHRASE", "PASSBOLT_TEST_USER_EMAIL")

	baseURL := os.Getenv("PASSBOLT_BASE_URL")
	privateKey := os.Getenv("PASSBOLT_PRIVATE_KEY")
	passphrase := os.Getenv("PASSBOLT_PASSPHRASE")
	username := os.Getenv("PASSBOLT_TEST_USER_EMAIL")
	userID := testAccPermissionUserID(t, baseURL, privateKey, passphrase, username)
	ctx := t.Context()
	client, err := api.NewClient(nil, "", baseURL, privateKey, passphrase)
	if err != nil {
		t.Fatalf("creating Passbolt API client: %v", err)
	}
	if err := client.Login(ctx); err != nil {
		t.Fatalf("logging in to Passbolt API: %v", err)
	}
	t.Cleanup(func() { _ = client.Logout(context.Background()) })

	baseConfig := testPassboltProviderConfig(baseURL, privateKey, passphrase) + fmt.Sprintf(`
resource "passbolt_folder" "shared" {
  name = %q
}
`, testAccName("acc-folder-permission-user", testAccSuffix()))
	configRead := testFolderUserPermissionConfig(baseConfig, username, "read")
	configUpdate := testFolderUserPermissionConfig(baseConfig, username, "update")

	const address = "passbolt_folder_permission.user"
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: configRead,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(address, "username", username),
					resource.TestCheckResourceAttr(address, "permission", "read"),
					testCheckFolderUserGrant(ctx, client, userID, 1),
				),
			},
			{
				Config: configUpdate,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(address, "permission", "update"),
					testCheckFolderUserGrant(ctx, client, userID, 7),
				),
			},
			{ResourceName: address, ImportState: true, ImportStateVerify: true},
			{Config: configUpdate, PlanOnly: true},
			{Config: baseConfig, Check: testCheckFolderUserGrant(ctx, client, userID, 0)},
		},
	})
}

func testFolderUserPermissionConfig(baseConfig, username, permission string) string {
	return baseConfig + fmt.Sprintf(`
resource "passbolt_folder_permission" "user" {
  folder_id  = passbolt_folder.shared.id
  username   = %q
  permission = %q
}
`, username, permission)
}

func testCheckFolderUserGrant(ctx context.Context, client *api.Client, userID string, want int) resource.TestCheckFunc {
	return func(state *terraform.State) error {
		folderState, ok := state.RootModule().Resources["passbolt_folder.shared"]
		if !ok {
			return fmt.Errorf("shared folder not found in Terraform state")
		}

		folder, err := client.GetFolder(ctx, folderState.Primary.ID, &api.GetFolderOptions{ContainPermissions: true})
		if err != nil {
			return fmt.Errorf("reading folder permissions: %w", err)
		}

		var got int
		for _, permission := range folder.Permissions {
			if permission.ARO == "User" && permission.AROForeignKey == userID {
				got = permission.Type

				break
			}
		}
		if got != want {
			return fmt.Errorf("expected user folder permission %d, got %d (0 means no grant)", want, got)
		}

		return nil
	}
}

func testStepCreatePermissionWithGroup(
	baseURL,
	privateKey,
	passphrase,
	managerID,
	groupName,
	folderName,
	permission string) resource.TestStep {
	return resource.TestStep{
		Config: testPermissionWithGroupConfig(baseURL, privateKey, passphrase, managerID, groupName, folderName, permission),
		Check: resource.ComposeTestCheckFunc(
			resource.TestCheckResourceAttr("passbolt_group.test", "name", groupName),
			resource.TestCheckResourceAttr("passbolt_folder.shared", "name", folderName),
			resource.TestCheckResourceAttr("passbolt_folder_permission.perm", "permission", permission),
		),
	}
}

func testStepNoDriftPermissionWithGroup(
	baseURL,
	privateKey,
	passphrase,
	managerID,
	groupName,
	folderName,
	permission string) resource.TestStep {
	return resource.TestStep{
		Config: testPermissionWithGroupConfig(baseURL, privateKey, passphrase, managerID, groupName, folderName, permission),
		Check: resource.ComposeTestCheckFunc(
			resource.TestCheckResourceAttr("passbolt_folder_permission.perm", "permission", permission),
		),
	}
}

func testStepUpdatePermissionWithGroup(
	baseURL,
	privateKey,
	passphrase,
	managerID,
	groupName,
	folderName,
	permission string) resource.TestStep {
	return resource.TestStep{
		Config: testPermissionWithGroupConfig(baseURL, privateKey, passphrase, managerID, groupName, folderName, permission),
		Check: resource.ComposeTestCheckFunc(
			resource.TestCheckResourceAttr("passbolt_folder_permission.perm", "permission", permission),
		),
	}
}

func testPermissionWithGroupConfig(
	baseURL,
	privateKey,
	passphrase,
	managerID,
	groupName,
	folderName,
	permission string,
) string {
	return fmt.Sprintf(`
provider "passbolt" {
  base_url    = "%s"
  private_key = <<EOF
%s
EOF
  passphrase  = "%s"
}

resource "passbolt_group" "test" {
  name     = "%s"
  managers = ["%s"]
}

resource "passbolt_folder" "shared" {
  name = "%s"
}

resource "passbolt_folder_permission" "perm" {
  folder_id  = passbolt_folder.shared.id
  group_name = passbolt_group.test.name
  permission = "%s"
}
`, baseURL, privateKey, passphrase, groupName, managerID, folderName, permission)
}
