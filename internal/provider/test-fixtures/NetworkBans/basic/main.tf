data "supabase_network_bans" "test" {
  project_ref = var.project_ref
}

variable "project_ref" {
  nullable    = false
  description = "The ref of the shared test project"
}
