data "supabase_edge_function_bundle" "test" {
  source_dir = var.functions_dir
  entrypoint = "hello/index.ts"
  include    = ["hello/templates/**"]
}

resource "supabase_edge_function" "test" {
  project_ref = var.project_ref
  slug        = var.slug
  bundle      = data.supabase_edge_function_bundle.test
  verify_jwt  = false
}

variable "project_ref" {
  nullable    = false
  description = "The ref of the shared test project"
}

variable "slug" {
  nullable = false
}

variable "functions_dir" {
  nullable    = false
  description = "Absolute path to a functions directory with hello/ and _shared/"
}
