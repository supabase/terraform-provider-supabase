# Create a project resource
resource "supabase_project" "production" {
  organization_id              = var.organization_id
  name                         = "tf-example"
  database_password_wo         = var.database_password
  database_password_wo_version = 1
  region                       = "ap-southeast-1"
}

# Retrieve the project's API keys (careful with sensitive data!)
data "supabase_apikeys" "production" {
  project_ref = supabase_project.production.id
}

output "publishable_key" {
  value     = data.supabase_apikeys.production.publishable_key
  sensitive = true
}
