# Define a linked project variable as user input
variable "linked_project" {
  type = string
}

import {
  to = supabase_project.production
  id = var.linked_project
}

# Import a project resource
resource "supabase_project" "production" {
  organization_id              = var.organization_id
  name                         = "tf-example"
  database_password_wo         = var.database_password
  database_password_wo_version = 1
  region                       = "ap-southeast-1"
}
