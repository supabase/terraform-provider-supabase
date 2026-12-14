variable "stripe_secret_key" {
  type      = string
  sensitive = true
}

variable "openai_api_key" {
  type      = string
  sensitive = true
}

resource "supabase_edge_function_secrets" "example" {
  project_ref = "mayuaycdtijbctgqbycg"

  secrets = [
    {
      name  = "STRIPE_SECRET_KEY"
      value = var.stripe_secret_key
    },
    {
      name  = "OPENAI_API_KEY"
      value = var.openai_api_key
    },
    {
      # Values that aren't sensitive can be written in the configuration.
      name  = "APP_ENV"
      value = "production"
    },
  ]
}
