provider "supabase" {
  access_token = "test"
  endpoint     = var.endpoint
}

resource "supabase_apikey" "first" {
  project_ref = var.project_ref
  name        = "first_key"
  type        = "secret"
}

resource "supabase_apikey" "second" {
  count       = var.use_second ? 1 : 0
  project_ref = var.project_ref
  name        = "second_key"
  type        = "secret"
}

resource "supabase_edge_function_secrets" "test" {
  project_ref = var.project_ref
  secrets = var.use_second ? [
    {
      name  = "SECOND_KEY"
      value = supabase_apikey.second[0].api_key
    }
  ] : [
    {
      name  = "FIRST_KEY"
      value = supabase_apikey.first.api_key
    }
  ]
}

variable "endpoint" {
  type     = string
  nullable = false
}

variable "project_ref" {
  type     = string
  nullable = false
}

variable "use_second" {
  type    = bool
  default = false
}
