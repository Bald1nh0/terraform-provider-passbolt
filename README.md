# terraform-provider-passbolt

Terraform provider for [Passbolt](https://www.passbolt.com). Manage users, groups, folders, passwords, and permissions with Terraform.

Supports Passbolt CE/PRO, self-hosted deployments, AWS SSM-backed secret workflows, and Terraform-native onboarding/offboarding.

[![Terraform Registry](https://img.shields.io/badge/Terraform%20Registry-Bald1nh0%2Fpassbolt-623CE4?logo=terraform)](https://registry.terraform.io/providers/Bald1nh0/passbolt/latest/docs)
[![Latest Release](https://img.shields.io/github/v/release/Bald1nh0/terraform-provider-passbolt?display_name=tag)](https://github.com/Bald1nh0/terraform-provider-passbolt/releases)
[![License: MIT](https://img.shields.io/badge/License-MIT-green.svg)](./LICENCE)

- Registry Docs: <https://registry.terraform.io/providers/Bald1nh0/passbolt/latest/docs>
- Examples: [./examples](./examples)
- Templates: [./templates](./templates)
- Changelog: [./CHANGELOG.md](./CHANGELOG.md)

## Quick start

```hcl
terraform {
  required_providers {
    passbolt = {
      source  = "Bald1nh0/passbolt"
      version = "~> 1.11"
    }
  }
}

variable "passbolt_passphrase" {
  description = "Passphrase for the Passbolt PGP private key."
  type        = string
  sensitive   = true
}

provider "passbolt" {
  base_url    = "https://passbolt.example.com/"
  private_key = file("${path.module}/passbolt-private.asc")
  passphrase  = var.passbolt_passphrase
}
```

`base_url`, `private_key`, and `passphrase` can also be supplied through the `PASSBOLT_URL`, `PASSBOLT_KEY`, and `PASSBOLT_PASS` environment variables.

## Why this provider?

- Manage Passbolt users, groups, folders, passwords, and permissions with Terraform.
- Support Passbolt CE and PRO deployments with the same provider.
- Resolve `folder_parent` by unique folder name, folder UUID, or absolute path such as `/application_A/prod`.
- Use exact `data.passbolt_user` lookups that return active users by default, with opt-in inactive lookups.
- Import major resources into Terraform state for gradual adoption.
- Integrate external secrets from AWS SSM Parameter Store or Secrets Manager.

## Supported resources and data sources

### Resources

- [`passbolt_user`](./docs/resources/user.md)
- [`passbolt_group`](./docs/resources/group.md)
- [`passbolt_folder`](./docs/resources/folder.md)
- [`passbolt_password`](./docs/resources/password.md)
- [`passbolt_password_permission`](./docs/resources/password_permission.md)
- [`passbolt_folder_permission`](./docs/resources/folder_permission.md)

### Data sources

- [`passbolt_user`](./docs/data-sources/user.md)
- [`passbolt_group`](./docs/data-sources/group.md)
- [`passbolt_folders`](./docs/data-sources/folders.md)
- [`passbolt_password`](./docs/data-sources/password.md)
- [`passbolt_passwords`](./docs/data-sources/passwords.md)

## Common use cases

- Onboard and offboard Passbolt users, roles, and groups with Terraform.
- Sync application secrets from AWS SSM Parameter Store into Passbolt with either legacy or write-only secret flows.
- Manage shared folders, password group access, and direct password user access for DevOps or platform teams.

## Requirements

- Terraform 0.13+ (tested with 1.3+)
- Terraform 1.11+ to use `passbolt_password.password_wo`
- Go 1.27.5+ (for building the provider)
- Passbolt server 3.0+ (self-hosted, tested on CE/PRO)

## Local development install

```sh
make build
make install
```

`make install` uses the `PLUGIN_NAMESPACE`, `VERSION`, `OS`, and `ARCH` values from the [Makefile](./Makefile). Adjust them if you need a custom local namespace or target platform.

## Provider configuration examples

### Basic configuration (local/dev use)

Best for quick tests and ephemeral environments.

```hcl
provider "passbolt" {
  base_url    = "https://passbolt.example.com/"
  private_key = <<EOT
...
EOT
  passphrase  = "example_passphrase"
}
```

### Recommended: load provider credentials from AWS SSM Parameter Store

Store your PGP private key in AWS SSM Parameter Store as a SecureString, then load it in Terraform:

```hcl
data "aws_ssm_parameter" "passbolt_private_key" {
  name            = "/passbolt/private_key"
  with_decryption = true
}

data "aws_ssm_parameter" "passbolt_private_key_passphrase" {
  name            = "/passbolt/private_key_passphrase"
  with_decryption = true
}

provider "passbolt" {
  base_url    = "https://passbolt.example.com/"
  private_key = data.aws_ssm_parameter.passbolt_private_key.value
  passphrase  = data.aws_ssm_parameter.passbolt_private_key_passphrase.value
}
```

> _This keeps your provider credentials out of the repository, but the decrypted `aws_ssm_parameter` values are still persisted in Terraform state. Prefer environment variables or other runtime secret injection if those credentials must stay out of state entirely._

---

## Resource: passbolt_folder

Creates a new folder in Passbolt.

Supports legacy v4 folder metadata and v5 encrypted folder metadata. Leave `metadata_type` unset to use the Passbolt server default for new folders without migrating existing folders. Set `metadata_type = "v5"` on a managed folder to explicitly create or upgrade it to encrypted metadata.

```hcl
resource "passbolt_folder" "application_a" {
  name          = "application_A"
  metadata_type = "v5"
}

resource "passbolt_folder" "application_a_prod" {
  name          = "prod"
  folder_parent = passbolt_folder.application_a.id
}

resource "passbolt_folder" "application_a_prod_sub_folder_3" {
  name          = "sub_folder_3"
  folder_parent = "/application_A/prod"
}
```

`folder_parent` accepts a unique folder name, a folder UUID, or an absolute path such as `/application_A/prod`.

---

## Resource: passbolt_password

Creates a new password in Passbolt and can share it with groups.

Supports legacy v4 resources and v5 encrypted metadata resources. New resources follow the Passbolt server's default resource metadata type: if the server default is encrypted metadata, the provider creates `v5-default` password resources; if the server default is legacy metadata, it creates v4 resources.

Set `metadata_type = "v5"` to explicitly create or upgrade a managed password to encrypted metadata. Leave it unset to keep the current server-default behavior without migrating existing passwords.

`passbolt_password` supports two secret flows:

- `password`: legacy flow, masked in CLI output but persisted in Terraform state.
- `password_wo` + `password_wo_version`: write-only flow, omitted from Terraform plan/state. Increment the version to rotate the password.

```hcl
variable "centrifugo_admin_password" {
  description = "Password shared with the DevOps group."
  type        = string
  sensitive   = true
}

data "passbolt_group" "devops" {
  name = "DevOps"
}

resource "passbolt_password" "example" {
  name                = "centifugo_admin"
  username            = "admin"
  password_wo         = var.centrifugo_admin_password
  password_wo_version = 1
  uri                 = "https://centrifugo.example.com"
  folder_parent       = passbolt_folder.application_a_prod.id
  metadata_type       = "v5"
  share_groups        = [data.passbolt_group.devops.id]
}
```

`share_groups` is a convenience shortcut for group sharing. Use `passbolt_password_permission` when you need an explicit permission level or direct user sharing.

### Optional: legacy stateful flow

Use this only if you intentionally accept the Terraform state risk and want the old drift-detectable behavior.

```hcl
variable "centrifugo_admin_password_stateful" {
  description = "Password persisted in Terraform state."
  type        = string
  sensitive   = true
}

resource "passbolt_password" "example_stateful" {
  name     = "centifugo_admin_legacy"
  username = "admin"
  password = var.centrifugo_admin_password_stateful
  uri      = "https://centrifugo.example.com"
}
```

> _Less secure:_ even when the input variable is marked `sensitive`, Terraform still stores `password` in state. Prefer `password_wo` for new configurations.

### Example: Using secret from AWS SSM

You can pull a secret from AWS and inject it into Passbolt using Terraform:

```hcl
data "aws_ssm_parameter" "centrifugo_admin_password" {
  name            = "/centrifugo/admin_password"
  with_decryption = true
}

data "passbolt_group" "backend" {
  name = "Backend"
}

resource "passbolt_password" "centrifugo_admin_password" {
  name                = "CentrifugoAdmin"
  password_wo         = data.aws_ssm_parameter.centrifugo_admin_password.value
  password_wo_version = 1
  username            = "no_need"
  uri                 = "https://centrifugo-dev.example.com/"
  folder_parent       = "Backend"
  share_groups        = [data.passbolt_group.backend.id]
}
```

> _`password_wo` keeps the secret out of the `passbolt_password` state entry, but the upstream `data.aws_ssm_parameter` value is still stored in Terraform state. Use an ephemeral source or runtime secret injection if you need the full workflow to avoid state persistence._

---

## Resource: passbolt_password_permission

Share a Passbolt password with a group or a user using an explicit permission level.

```hcl
resource "passbolt_password_permission" "devops_group_update" {
  resource_id = passbolt_password.example.id
  group_name  = "DevOps"
  permission  = "update"
}

resource "passbolt_password_permission" "operator_read" {
  resource_id = passbolt_password.example.id
  username    = "operator@example.com"
  permission  = "read"
}
```

- **permission**: `"read"` = read-only, `"update"` = edit, `"owner"` = full/admin rights
- Exactly one of `group_name` or `username` must be set.
- To revoke sharing, remove the resource from your configuration.

---

## Resource: passbolt_folder_permission

Share a Passbolt folder with a group or an active user.

```hcl
resource "passbolt_folder" "shared" {
  name = "Critical"
}

resource "passbolt_folder_permission" "critical_devops" {
  folder_id  = passbolt_folder.shared.id
  group_name = "DevOps"
  permission = "update" # can be "read", "update", "owner"
}

resource "passbolt_folder_permission" "critical_operator" {
  folder_id  = passbolt_folder.shared.id
  username   = "operator@example.com"
  permission = "read"
}
```

- Exactly one of `group_name` or `username` must be set.
- Use `permission` to grant `"read"`, `"update"`, or `"owner"` access.
- Remove the resource from your configuration to revoke the grant.
- Use `passbolt_password_permission` to manage access to existing passwords inside the folder.

You can use `data.passbolt_user` + `passbolt_group` to create dynamic sharing logic:

```hcl
data "passbolt_user" "dev_manager" {
  username = "dev.lead@example.com"
}

data "passbolt_user" "dev_member" {
  username = "dev.member@example.com"
}

resource "passbolt_group" "developers" {
  name     = "Developers"
  managers = [data.passbolt_user.dev_manager.id]
  members  = [data.passbolt_user.dev_member.id]
}
```

---

## Resource: passbolt_group

```hcl
resource "passbolt_group" "example" {
  name                    = "Terraform Group Example"
  managers                = ["2a61bc5d-bbbb-aaaa-cccc-123456789abc"] # Must be active Passbolt user UUID
  members                 = ["3b72cd6e-cccc-bbbb-dddd-23456789abcd"] # Optional regular group members
  ignore_inactive_members = true
}
```

Passbolt requires at least one group manager. Regular members can be managed with `members`, and a user must not be present in both `managers` and `members`.

Group memberships require existing active Passbolt users. A user created by `passbolt_user` may not be available for `passbolt_group` membership in the same Terraform apply; create and activate the user first, then reference it from `passbolt_group` in a later apply.

If you already know a regular member UUID and want Terraform to keep retrying that membership after the invitation is accepted, set `ignore_inactive_members = true`. Inactive regular members that are already visible to the Passbolt API are skipped with a warning and retried on later applies. Terraform will continue to show that membership as a pending change until the user becomes active. Unknown or deleted user IDs still fail normally. Group managers remain strict and must already be active.

You can look up user UUIDs using `data "passbolt_user"` or manually fetch them from Passbolt. Note that `data "passbolt_user"` stays strict by default and returns only active, non-deleted users. Set `include_inactive = true` only when you intentionally need an inactive user's UUID to reach another resource. It does not add inactive users to groups by itself; `passbolt_group.ignore_inactive_members` is what skips inactive regular members during group apply.

---

## Data Source: passbolt_user

```hcl
data "passbolt_user" "admin" {
  username = "admin@example.com"
}

data "passbolt_user" "pending_member" {
  username         = "pending.member@example.com"
  include_inactive = true
}

output "user_id" {
  value = data.passbolt_user.admin.id
}
```

- Looks up users by **exact** email match
- Returns only **active, non-deleted** Passbolt users by default
- Can return inactive, non-deleted users when `include_inactive = true`
- Returns `user id`, `active`, `role`, `first_name`, and `last_name`
- Can be used to assign managers in `passbolt_group`, or resolve dependencies
- `include_inactive` only affects lookup; inactive users should only be used where the target resource explicitly supports them, for example regular `passbolt_group.members` with `ignore_inactive_members = true`

## Data Source: passbolt_group

Look up a group by name, and get its ID.

```hcl
data "passbolt_group" "devops" {
  name = "DevOps"
}

output "group_id" {
  value = data.passbolt_group.devops.id
}
```

Can be used with share_groups in passbolt_password and passbolt_folder_permission.

## Data Source: passbolt_folders

Look up all folders, including their resolved absolute paths.

The data source decrypts v5 folder metadata when the authenticated user has access to the folder metadata key, so `name` and `path` work for both v4 and v5 folders.

```hcl
data "passbolt_folders" "all" {}

output "all_folder_paths" {
  value = [for f in data.passbolt_folders.all.folders : f.path]
}
```

## Data Source: passbolt_password

Fetch a Passbolt secret by UUID and expose its metadata and sensitive password value. Use `metadata_type_actual` to read its current format (`v4` or `v5`).

```hcl
data "passbolt_password" "db_admin" {
  id = "12345678-90ab-cdef-1234-567890abcdef"
}

output "db_admin_username" {
  value = data.passbolt_password.db_admin.username
}

output "db_admin_metadata_type" {
  value = data.passbolt_password.db_admin.metadata_type_actual
}

output "db_admin_password" {
  sensitive = true
  value     = data.passbolt_password.db_admin.password
}
```

## Data Source: passbolt_passwords

List accessible Passbolt entries by ID, name, and parent folder ID. Set `folder_id` to select entries directly inside a folder. Entries at the root have an empty `folder_parent_id`.

```hcl
data "passbolt_passwords" "all" {}

output "passbolt_entry_ids" {
  value = [for entry in data.passbolt_passwords.all.passwords : entry.id]
}
```

The data source reads v4 names and decrypts v5 names using the authenticated user's metadata keys. When a key is unavailable or the SDK lacks a schema for the resource type, Terraform keeps the entry, sets its name to `null`, and reports a warning. Pass a listed ID to `data.passbolt_password` to retrieve an individual secret value.

## Development

- Build locally with `make build` and install with `make install`.
- Register new resources in `provider.go`.
- See `internal/provider/*` for implementation examples.
- PRs (with issue or description please!) are welcome.

## Testing

- Unit tests: `go test ./...`
- Acceptance tests: `TF_ACC=1 go test ./... -count=1 -v`
- Acceptance test environment:
  - `PASSBOLT_BASE_URL`
  - `PASSBOLT_PRIVATE_KEY`
  - `PASSBOLT_PASSPHRASE`
  - `PASSBOLT_MANAGER_ID`
  - `PASSBOLT_TEST_USER_EMAIL`
  - `PASSBOLT_TEST_EMAIL_DOMAIN` (optional; defaults to `example.com` for generated acceptance-test users)
  - `PASSBOLT_MEMBER_ID` (optional; must be different from `PASSBOLT_MANAGER_ID`)
  - `PASSBOLT_DECRYPT_TEST_USER_EMAIL` (optional; dedicated user for decrypt-after-group-update acceptance coverage)
  - `PASSBOLT_DECRYPT_TEST_USER_ID` (optional; dedicated user UUID for decrypt-after-group-update acceptance coverage)
  - `PASSBOLT_DECRYPT_TEST_USER_PRIVATE_KEY` (optional; dedicated user private key for decrypt-after-group-update acceptance coverage)
  - `PASSBOLT_DECRYPT_TEST_USER_PASSPHRASE` (optional; dedicated user passphrase for decrypt-after-group-update acceptance coverage)

---

## Documentation Generation

This provider uses [terraform-plugin-docs](https://github.com/hashicorp/terraform-plugin-docs) for automatic documentation generation.

**To generate or update documentation in the `docs/` directory:**

1. Ensure you have all dependencies (see Go requirements above):

    ```sh
    go install github.com/hashicorp/terraform-plugin-docs/cmd/tfplugindocs@latest
    ```

2. Add or update examples in `examples/` and documentation templates in `templates/` as needed.

3. Run the following command from the project root:

    ```sh
    make docs
    ```

4. Check the generated Markdown files in the `docs/` directory before commit and push.

After pushing to the main branch and releasing a new tag, the Terraform Registry will automatically import your latest documentation files.

---

**Pro-tip:**  
All schema `Description` values, Terraform examples in `examples/`, and custom templates in `templates/` contribute to the generated Registry documentation. Keep all three in sync so the published docs stay accurate.
