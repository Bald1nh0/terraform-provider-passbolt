data "passbolt_password" "by_id" {
  id = "12345678-90ab-4cde-8fab-1234567890ab"
}

output "passbolt_password_username" {
  value = data.passbolt_password.by_id.username
}

output "passbolt_password_metadata_type" {
  value = data.passbolt_password.by_id.metadata_type_actual
}

output "passbolt_password_value" {
  sensitive = true
  value     = data.passbolt_password.by_id.password
}

# Use this secret in another resource:

# resource "aws_db_instance" "main" {
#   ...
#   master_username = data.passbolt_password.by_id.username
#   master_password = data.passbolt_password.by_id.password
# }
