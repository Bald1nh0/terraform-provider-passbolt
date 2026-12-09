variable "passbolt_folder_id" {
  description = "UUID of the Passbolt folder to list."
  type        = string
}

data "passbolt_passwords" "all" {}

data "passbolt_passwords" "in_folder" {
  folder_id = var.passbolt_folder_id
}

output "passbolt_entry_ids" {
  value = [for entry in data.passbolt_passwords.all.passwords : entry.id]
}

output "passbolt_folder_entry_metadata" {
  value = data.passbolt_passwords.in_folder.passwords
}
