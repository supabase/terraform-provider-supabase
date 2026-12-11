# Creates a database branch for the Git branch "develop".
resource "supabase_branch" "preview" {
  parent_project_ref = "mayuaycdtijbctgqbycg"
  git_branch         = "develop"
}

# A branch is its own project. Use its reference ID wherever another resource or
# data source asks for a project_ref.
output "branch_project_ref" {
  value = supabase_branch.preview.database.id
}
