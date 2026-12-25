resource "supabase_settings" "test" {
  project_ref = var.project_ref

  api      = var.api == null ? null : jsonencode(var.api)
  auth     = var.auth == null ? null : jsonencode(var.auth)
  database = var.database == null ? null : jsonencode(var.database)
  network  = var.network == null ? null : jsonencode(var.network)
  storage  = var.storage == null ? null : jsonencode(var.storage)

  ssl_enforcement = var.ssl_enforcement
}

variable "project_ref" {
  nullable = false
}

variable "api" {
  type    = any
  default = null
}

variable "auth" {
  type    = any
  default = null
}

variable "database" {
  type    = any
  default = null
}

variable "network" {
  type    = any
  default = null
}

variable "storage" {
  type    = any
  default = null
}

variable "ssl_enforcement" {
  type    = bool
  default = null
}
