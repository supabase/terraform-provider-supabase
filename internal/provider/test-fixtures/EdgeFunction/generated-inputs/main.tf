# The import map and the static file come from another resource's output, so their
# paths aren't known when Terraform plans.
resource "terraform_data" "import_map" {
  input = var.import_map
}

resource "terraform_data" "static_file" {
  input = var.static_file
}

resource "supabase_edge_function" "test" {
  project_ref = var.project_ref
  slug        = var.slug
  entrypoint  = var.entrypoint
  import_map  = terraform_data.import_map.output
  static_files = [
    terraform_data.static_file.output,
    var.include_extra_static_file ? terraform_data.static_file.output : null,
  ]
}

variable "project_ref" {
  nullable    = false
  description = "The ref of the shared test project"
}

variable "slug" {
  nullable = false
}

variable "entrypoint" {
  nullable    = false
  description = "Absolute path to the function entrypoint"
}

variable "import_map" {
  nullable    = false
  description = "Absolute path to the import map"
}

variable "static_file" {
  nullable    = false
  description = "Absolute path to a static file"
}

variable "include_extra_static_file" {
  type    = bool
  default = false
}
