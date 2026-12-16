resource "supabase_third_party_auth" "test" {
  project_ref     = var.project_ref
  oidc_issuer_url = var.oidc_issuer_url
  jwks_url        = var.jwks_url
  custom_jwks     = var.custom_jwks
}

variable "project_ref" {
  nullable    = false
  description = "The ref of the shared test project"
}

variable "oidc_issuer_url" {
  default = null
}

variable "jwks_url" {
  default = null
}

variable "custom_jwks" {
  default = null
}
