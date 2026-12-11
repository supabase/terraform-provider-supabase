resource "supabase_apikey" "test" {
  project_ref = var.project_ref
  name        = var.name
  description = var.description
  type        = var.type
}

variable "project_ref" {
  nullable    = false
  description = "The ref of the shared test project"
}

variable "name" {
  nullable = false
}

variable "description" {
  default = null
}

variable "type" {
  default = null
}
