resource "supabase_edge_function" "test" {
  project_ref = var.project_ref
  slug        = var.slug
  name        = var.name
  entrypoint  = var.entrypoint
  verify_jwt  = var.verify_jwt
}

variable "project_ref" {
  nullable    = false
  description = "The ref of the shared test project"
}

variable "slug" {
  nullable = false
}

variable "name" {
  default = null
}

variable "verify_jwt" {
  default = null
}

variable "entrypoint" {
  nullable    = false
  description = "Absolute path to the function entrypoint"
}
