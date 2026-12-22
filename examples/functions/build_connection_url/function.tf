resource "supabase_branch" "preview" {
  parent_project_ref = "mayuaycdtijbctgqbycg"
  git_branch         = "develop"
}

# Reads the branch's connection details without storing them in state.
ephemeral "supabase_branch" "preview" {
  id = supabase_branch.preview.id
}

# Builds the connection URL of the branch database. Like the values it uses,
# the local is ephemeral.
locals {
  preview_database_url = provider::supabase::build_connection_url(
    ephemeral.supabase_branch.preview.user,
    ephemeral.supabase_branch.preview.password,
    ephemeral.supabase_branch.preview.host,
    ephemeral.supabase_branch.preview.port,
    "postgres",
    { sslmode = "require" }, # Optional query parameters.
  )
}
