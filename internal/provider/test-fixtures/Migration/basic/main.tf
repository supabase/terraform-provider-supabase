resource "supabase_migration" "test" {
  project_ref = var.project_ref
  name        = var.name
  query       = var.query
  rollback    = var.rollback
}

variable "project_ref" {
  nullable    = false
  description = "The ref of the shared test project"
}

variable "name" {
  default = "acc_test_widgets"
}

variable "query" {
  default = "create table if not exists public.acc_test_widgets (id bigint primary key);"
}

variable "rollback" {
  default = "drop table if exists public.acc_test_widgets;"
}
