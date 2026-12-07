variable "organization_id" {
  type = string
}

variable "database_password" {
  type      = string
  sensitive = true
}
