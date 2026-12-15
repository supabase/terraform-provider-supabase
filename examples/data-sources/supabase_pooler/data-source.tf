# Looks up the pooler connection strings of a project, for example to pass
# them to an application. Replace [YOUR-PASSWORD] with the database password.
data "supabase_pooler" "production" {
  project_ref = "mayuaycdtijbctgqbycg"
}

output "transaction_pooler_url" {
  value = lookup(data.supabase_pooler.production.url, "transaction", null)
}
