package provider_test

import (
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

func TestAccPasswordsDataSource_discovery(t *testing.T) {
	t.Parallel()

	requireAcceptanceEnv(t, "PASSBOLT_BASE_URL", "PASSBOLT_PRIVATE_KEY", "PASSBOLT_PASSPHRASE")
	providerConfig := testPassboltProviderConfig(
		os.Getenv("PASSBOLT_BASE_URL"), os.Getenv("PASSBOLT_PRIVATE_KEY"), os.Getenv("PASSBOLT_PASSPHRASE"),
	)
	suffix := testAccName("acc-password-discovery", testAccSuffix())
	initial := testPasswordsDiscoveryConfig(providerConfig, suffix, "parent")
	moved := testPasswordsDiscoveryConfig(providerConfig, suffix, "sibling")
	emptyFolder := statecheck.ExpectKnownValue(
		"data.passbolt_passwords.empty", tfjsonpath.New("passwords"), knownvalue.ListSizeExact(0),
	)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProviderFactories,
		Steps: []resource.TestStep{
			{Config: initial, Check: checkPasswordsDiscovery("parent"), ConfigStateChecks: []statecheck.StateCheck{emptyFolder}},
			{Config: initial, PlanOnly: true},
			{Config: moved, Check: checkPasswordsDiscovery("sibling"), ConfigStateChecks: []statecheck.StateCheck{emptyFolder}},
			{Config: moved, PlanOnly: true},
		},
	})
}

func testPasswordsDiscoveryConfig(providerConfig, suffix, secondFolder string) string {
	var config strings.Builder
	config.WriteString(providerConfig)
	for _, name := range []string{"parent", "sibling", "empty"} {
		config.WriteString(testPasswordsFolderConfig(name, suffix, "null"))
	}
	config.WriteString(testPasswordsFolderConfig("nested", suffix, "passbolt_folder.parent.id"))

	fixtures := []struct{ label, folder string }{
		{"root", "null"},
		{"first", "passbolt_folder.parent.id"},
		{"second", "passbolt_folder." + secondFolder + ".id"},
		{"nested", "passbolt_folder.nested.id"},
		{"sibling", "passbolt_folder.sibling.id"},
	}
	addresses := make([]string, 0, len(fixtures))
	for _, item := range fixtures {
		config.WriteString(testPasswordsFixtureConfig(item.label, suffix, item.folder, "null"))
		addresses = append(addresses, passwordsFixtureAddress(item.label))
	}

	config.WriteString(testPasswordsListConfig("all", "null", addresses))
	for _, name := range []string{"parent", "sibling", "empty", "nested"} {
		config.WriteString(testPasswordsListConfig(name, "passbolt_folder."+name+".id", addresses))
	}

	return config.String()
}

func testPasswordsFolderConfig(label, suffix, folderParent string) string {
	return fmt.Sprintf(`
resource "passbolt_folder" %q {
  name          = %q
  folder_parent = %s
}
`, label, label+"-"+suffix, folderParent)
}

func testPasswordsFixtureConfig(label, suffix, folderParent, metadataType string) string {
	return fmt.Sprintf(`
resource "passbolt_password" %q {
  name                = %q
  username            = "fixture-user"
  uri                 = "https://example.com"
  folder_parent       = %s
  metadata_type       = %s
  password_wo         = "test-fixture-password"
  password_wo_version = 1
}
`, label, label+"-"+suffix, folderParent, metadataType)
}

func testPasswordsListConfig(label, folder string, fixtureAddresses []string) string {
	return fmt.Sprintf(`
data "passbolt_passwords" %q {
  folder_id  = %s
  depends_on = [%s]
}
`, label, folder, strings.Join(fixtureAddresses, ", "))
}

func checkPasswordsDiscovery(secondFolder string) resource.TestCheckFunc {
	const (
		parent  = "passbolt_folder.parent"
		sibling = "passbolt_folder.sibling"
		nested  = "passbolt_folder.nested"
	)
	byFolder := map[string]map[string]string{
		"parent":  {"first": parent},
		"sibling": {"sibling": sibling},
	}
	secondFolderAddress := "passbolt_folder." + secondFolder
	byFolder[secondFolder]["second"] = secondFolderAddress

	checks := []resource.TestCheckFunc{
		checkPasswordsDataSourceListing("data.passbolt_passwords.all", false, map[string]string{
			"root": "", "first": parent, "second": secondFolderAddress, "nested": nested, "sibling": sibling,
		}),
		checkPasswordsDataSourceListing("data.passbolt_passwords.nested", true, map[string]string{"nested": nested}),
	}
	for folder, fixtures := range byFolder {
		address := "data.passbolt_passwords." + folder
		checks = append(checks, checkPasswordsDataSourceListing(address, true, fixtures))
	}

	return resource.ComposeAggregateTestCheckFunc(checks...)
}

func TestAccPasswordsDataSource_metadataFormats(t *testing.T) {
	t.Parallel()

	requireAcceptanceEnv(t, "PASSBOLT_BASE_URL", "PASSBOLT_PRIVATE_KEY", "PASSBOLT_PASSPHRASE")
	baseURL := os.Getenv("PASSBOLT_BASE_URL")
	privateKey := os.Getenv("PASSBOLT_PRIVATE_KEY")
	passphrase := os.Getenv("PASSBOLT_PASSPHRASE")
	settings := requireResourceMetadataSettings(t, baseURL, privateKey, passphrase)
	formats := make([]string, 0, 2)
	if settings.AllowCreationOfV4Resources {
		formats = append(formats, "v4")
	}
	if settings.AllowCreationOfV5Resources {
		formats = append(formats, "v5")
	}
	if len(formats) == 0 {
		t.Skip("Passbolt server disables v4 and v5 resource creation")
	}
	t.Logf("Passbolt metadata formats covered: %v", formats)

	suffix := testAccName("acc-password-metadata", testAccSuffix())
	providerConfig := testPassboltProviderConfig(baseURL, privateKey, passphrase)
	config := testPasswordsMetadataFormatsConfig(providerConfig, suffix, formats)
	fixtures := make(map[string]string, len(formats))
	checks := make([]resource.TestCheckFunc, 0, len(formats)+1)
	for _, format := range formats {
		fixtures[format] = "passbolt_folder.formats"
		check := resource.TestCheckResourceAttr(passwordsFixtureAddress(format), "metadata_type_actual", format)
		checks = append(checks, check)
	}
	checks = append(checks, checkPasswordsDataSourceListing("data.passbolt_passwords.formats", true, fixtures))

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProviderFactories,
		Steps: []resource.TestStep{
			{Config: config, Check: resource.ComposeAggregateTestCheckFunc(checks...)},
			{Config: config, PlanOnly: true},
		},
	})
}

func testPasswordsMetadataFormatsConfig(providerConfig, suffix string, formats []string) string {
	var config strings.Builder
	config.WriteString(providerConfig)
	config.WriteString(testPasswordsFolderConfig("formats", suffix, "null"))

	addresses := make([]string, 0, len(formats))
	for _, format := range formats {
		config.WriteString(testPasswordsFixtureConfig(format, suffix, "passbolt_folder.formats.id", strconv.Quote(format)))
		addresses = append(addresses, passwordsFixtureAddress(format))
	}
	config.WriteString(testPasswordsListConfig("formats", "passbolt_folder.formats.id", addresses))

	return config.String()
}

func TestAccPasswordsDataSource_invalidFolderID(t *testing.T) {
	t.Parallel()

	requireAcceptanceEnv(t, "PASSBOLT_BASE_URL", "PASSBOLT_PRIVATE_KEY", "PASSBOLT_PASSPHRASE")
	config := testPassboltProviderConfig(
		os.Getenv("PASSBOLT_BASE_URL"), os.Getenv("PASSBOLT_PRIVATE_KEY"), os.Getenv("PASSBOLT_PASSPHRASE"),
	) + `
data "passbolt_passwords" "invalid" {
  folder_id = "not-a-folder-id"
}
`
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProviderFactories,
		Steps: []resource.TestStep{{
			Config:      config,
			ExpectError: regexp.MustCompile(`(?is)(folder_id.*uuid|uuid.*folder_id)`),
		}},
	})
}

func checkPasswordsDataSourceListing(
	dataAddress string, exact bool, fixtures map[string]string,
) resource.TestCheckFunc {
	return func(state *terraform.State) error {
		index, err := passwordsDataSourceIndex(state, dataAddress)
		if err != nil {
			return err
		}
		if exact && len(index) != len(fixtures) {
			return fmt.Errorf("%s contains %d entries, expected %d", dataAddress, len(index), len(fixtures))
		}
		for key, folderAddress := range fixtures {
			if err := checkPasswordsDataSourceFixture(state, dataAddress, index, key, folderAddress); err != nil {
				return err
			}
		}

		return nil
	}
}

func passwordsDataSourceIndex(state *terraform.State, address string) (map[string]int, error) {
	data := state.RootModule().Resources[address]
	if data == nil || data.Primary == nil {
		return nil, fmt.Errorf("%s not found in Terraform state", address)
	}
	count, err := strconv.Atoi(data.Primary.Attributes["passwords.#"])
	if err != nil {
		return nil, fmt.Errorf("reading %s entry count: %w", address, err)
	}
	index := make(map[string]int, count)
	previous := ""
	for i := range count {
		id := data.Primary.Attributes[fmt.Sprintf("passwords.%d.id", i)]
		if id <= previous {
			return nil, fmt.Errorf("%s entries are not strictly ordered by ID at index %d", address, i)
		}
		index[id] = i
		previous = id
	}

	return index, nil
}

func checkPasswordsDataSourceFixture(
	state *terraform.State, dataAddress string, index map[string]int, key, folderAddress string,
) error {
	address := passwordsFixtureAddress(key)
	fixture := state.RootModule().Resources[address]
	if fixture == nil || fixture.Primary == nil {
		return fmt.Errorf("%s not found in Terraform state", address)
	}
	position, ok := index[fixture.Primary.ID]
	if !ok {
		return fmt.Errorf("%s is missing %s", dataAddress, address)
	}
	folderID := ""
	if folderAddress != "" {
		folder := state.RootModule().Resources[folderAddress]
		if folder == nil || folder.Primary == nil {
			return fmt.Errorf("%s not found in Terraform state", folderAddress)
		}
		folderID = folder.Primary.ID
	}

	prefix := fmt.Sprintf("passwords.%d.", position)

	return resource.ComposeAggregateTestCheckFunc(
		resource.TestCheckResourceAttrPair(dataAddress, prefix+"name", address, "name"),
		resource.TestCheckResourceAttr(dataAddress, prefix+"folder_parent_id", folderID),
		resource.TestCheckNoResourceAttr(dataAddress, prefix+"password"),
	)(state)
}

func passwordsFixtureAddress(key string) string {
	return "passbolt_password." + key
}
