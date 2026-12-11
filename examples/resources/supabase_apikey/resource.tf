# A secret key for server-side code, such as a backend service.
resource "supabase_apikey" "backend" {
  project_ref = "mayuaycdtijbctgqbycg"
  name        = "backend"
  description = "Used by the backend service"
}

# Pass the key to the system that needs it. Keep the output sensitive.
output "backend_key" {
  value     = supabase_apikey.backend.api_key
  sensitive = true
}
