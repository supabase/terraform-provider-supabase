data "supabase_apikeys" "test" {
  project_ref = var.project_ref
  depends_on  = [supabase_apikey.test]
}

resource "supabase_apikey" "test" {
  project_ref = var.project_ref
  name        = var.name
}

variable "project_ref" {
  nullable    = false
  description = "The ref of the shared test project"
}

variable "name" {
  nullable = false
}
