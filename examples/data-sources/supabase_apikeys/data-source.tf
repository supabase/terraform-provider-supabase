# Reads the keys of a project, for example to pass them to an application.
data "supabase_apikeys" "production" {
  project_ref = "mayuaycdtijbctgqbycg"
}

output "publishable_key" {
  value     = data.supabase_apikeys.production.publishable_key
  sensitive = true
}
