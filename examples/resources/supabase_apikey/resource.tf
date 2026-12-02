resource "supabase_apikey" "new" {
  project_ref = "mayuaycdtijbctgqbycg"
  name        = "test"
}

resource "supabase_apikey" "browser" {
  project_ref = "mayuaycdtijbctgqbycg"
  name        = "browser"
  type        = "publishable"
}
