variable "project_ref" {
  type = string
}

# Fetch all branches of the project
data "supabase_branch" "all" {
  parent_project_ref = var.project_ref
}

# Mirror the production api settings onto each preview branch
resource "supabase_settings" "branch" {
  for_each = { for b in data.supabase_branch.all.branches : b.project_ref => b }

  project_ref = each.key

  api = supabase_settings.production.api
}
