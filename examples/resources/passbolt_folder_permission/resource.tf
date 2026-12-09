resource "passbolt_folder" "example" {
  name = "terraform_test_folder"
}

resource "passbolt_folder_permission" "example" {
  folder_id  = passbolt_folder.example.id
  group_name = "Developers"
  permission = "update"
}

resource "passbolt_folder_permission" "operator_read" {
  folder_id  = passbolt_folder.example.id
  username   = "operator@example.com"
  permission = "read"
}
