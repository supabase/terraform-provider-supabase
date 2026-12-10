import {
  to = supabase_project.production
  id = "<project_ref>"
}

resource "supabase_project" "production" {
  organization_id   = "<organization_id>"
  name              = "<project_name>"
  region            = "<region>"
  database_password = "placeholder"

  lifecycle {
    ignore_changes = [database_password]
  }
}
