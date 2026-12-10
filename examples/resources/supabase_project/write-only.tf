variable "database_password" {
  type      = string
  sensitive = true
}

resource "supabase_project" "production" {
  organization_id              = "continued-brown-smelt"
  name                         = "foo"
  database_password_wo         = var.database_password
  database_password_wo_version = 1
  region                       = "us-east-1"
  instance_size                = "micro"
}
