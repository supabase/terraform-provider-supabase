resource "supabase_project" "test" {
  organization_id   = var.organization_id
  name              = var.project_name
  database_password = "barbaz"
  region            = "us-east-1"
}

resource "supabase_apikey" "first" {
  project_ref = supabase_project.test.id
  name        = "first_secret_key"
  type        = "secret"
}

resource "supabase_apikey" "second" {
  count       = var.include_second ? 1 : 0
  project_ref = supabase_project.test.id
  name        = "second_secret_key"
  type        = "secret"
}

resource "supabase_edge_function_secrets" "test" {
  project_ref = supabase_project.test.id
  secrets = concat(
    [
      {
        name  = "FIRST_KEY"
        value = supabase_apikey.first.api_key
      }
    ],
    var.include_second ? [
      {
        name  = "SECOND_KEY"
        value = supabase_apikey.second[0].api_key
      }
    ] : []
  )
}

variable "organization_id" {
  nullable    = false
  description = "The organization Id"
}

variable "project_name" {
  nullable = false
}

variable "include_second" {
  type    = bool
  default = false
}
