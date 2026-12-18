resource "supabase_branch" "preview" {
  parent_project_ref = "mayuaycdtijbctgqbycg"
  git_branch         = "develop"
}

# Reads the branch's connection details without storing them in state.
ephemeral "supabase_branch" "preview" {
  id = supabase_branch.preview.id
}

# Values from an ephemeral resource can only be used in other ephemeral contexts,
# such as provider configurations, write-only arguments and locals.
locals {
  preview_database_url = format(
    "postgresql://%s:%s@%s:%d/postgres",
    ephemeral.supabase_branch.preview.user,
    ephemeral.supabase_branch.preview.password,
    ephemeral.supabase_branch.preview.host,
    ephemeral.supabase_branch.preview.port,
  )
}
