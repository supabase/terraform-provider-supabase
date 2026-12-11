# Lists the branches of a project, other than its default branch.
data "supabase_branch" "all" {
  parent_project_ref = "mayuaycdtijbctgqbycg"
}

output "branch_project_refs" {
  value = [for branch in data.supabase_branch.all.branches : branch.project_ref]
}
