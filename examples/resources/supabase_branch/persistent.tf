# A persistent branch stays until you delete it, which suits a long-lived
# environment such as staging.
resource "supabase_branch" "staging" {
  parent_project_ref = "mayuaycdtijbctgqbycg"
  git_branch         = "staging"
  persistent         = true
}
