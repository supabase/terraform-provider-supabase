resource "supabase_edge_function" "test" {
  project_ref  = var.project_ref
  slug         = var.slug
  entrypoint   = "${var.functions_dir}/hello/index.ts"
  import_map   = "${var.functions_dir}/hello/deno.json"
  static_files = ["${var.functions_dir}/_shared/*.ts"]
  source_root  = var.source_root == "" ? null : var.source_root
  verify_jwt   = false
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

variable "source_root" {
  description = "source_root, or an empty string to leave it unset"
}
