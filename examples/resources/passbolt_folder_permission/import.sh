# Group grants use folder_id:group_name.
terraform import passbolt_folder_permission.example 1111aaaa-2222-bbbb-3333-cccc4444dddd:Developers

# User grants use user:folder_id:username.
terraform import passbolt_folder_permission.operator_read user:1111aaaa-2222-bbbb-3333-cccc4444dddd:operator@example.com
