resource "supabase_project" "test" {
  organization_id              = var.organization_id
  name                         = var.name
  database_password            = var.database_password
  database_password_wo         = var.database_password_wo
  database_password_wo_version = var.database_password_wo_version
  region                       = "us-east-1"
  instance_size                = "micro"
}

variable "organization_id" {
  nullable    = false
  description = "The organization Id"
}

variable "name" {
  nullable = false
}

variable "database_password" {
  default = null
}

variable "database_password_wo" {
  default = null
}

variable "database_password_wo_version" {
  default = null
}
