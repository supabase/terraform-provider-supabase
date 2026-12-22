variable "database_password" {
  type      = string
  sensitive = true
}

variable "connect_timeout" {
  type        = number
  default     = null
  description = "Seconds to wait for a connection. Leave it unset to use the client's default."
}

locals {
  # Sets several query parameters. The URL ends with
  # ?application_name=my-app&connect_timeout=10&sslmode=require
  app_database_url = provider::supabase::build_connection_url(
    "postgres",
    var.database_password,
    "db.mayuaycdtijbctgqbycg.supabase.co",
    5432,
    "postgres",
    {
      sslmode          = "require"
      connect_timeout  = 10
      application_name = "my-app"
    },
  )

  # Leaves out parameters that are null. While var.connect_timeout is unset,
  # the URL ends with ?sslmode=require
  worker_database_url = provider::supabase::build_connection_url(
    "postgres",
    var.database_password,
    "db.mayuaycdtijbctgqbycg.supabase.co",
    5432,
    "postgres",
    {
      sslmode         = "require"
      connect_timeout = var.connect_timeout
    },
  )
}
