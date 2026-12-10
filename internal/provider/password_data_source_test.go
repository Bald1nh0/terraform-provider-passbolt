package provider_test

import (
	"fmt"
	"os"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestAccPasswordDataSource_basic(t *testing.T) {
	t.Parallel()

	const dataAddress = "data.passbolt_password.by_id"

	requireAcceptanceEnv(t, "PASSBOLT_BASE_URL", "PASSBOLT_PRIVATE_KEY", "PASSBOLT_PASSPHRASE")

	baseURL := os.Getenv("PASSBOLT_BASE_URL")
	privateKey := os.Getenv("PASSBOLT_PRIVATE_KEY")
	passphrase := os.Getenv("PASSBOLT_PASSPHRASE")
	resourceName := testAccName("acc-ds-test", testAccSuffix())

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(`
provider "passbolt" {
  base_url    = "%s"
  private_key = <<EOF
%s
EOF
  passphrase  = "%s"
}

resource "passbolt_password" "example" {
  name     = "%s"
  username = "ds-user"
  uri      = "https://ds.example.com"
  password = "ds-secret"
}

data "passbolt_password" "by_id" {
  id = passbolt_password.example.id
}
`, baseURL, privateKey, passphrase, resourceName),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(dataAddress, "name", resourceName),
					resource.TestCheckResourceAttr(dataAddress, "username", "ds-user"),
					resource.TestCheckResourceAttr(dataAddress, "uri", "https://ds.example.com"),
					resource.TestCheckResourceAttr(dataAddress, "password", "ds-secret"),
					resource.TestCheckResourceAttrPair(
						dataAddress, "metadata_type_actual", "passbolt_password.example", "metadata_type_actual",
					),
				),
			},
		},
	})
}
