# A publishable key for browsers and apps. Row Level Security (RLS) applies to
# requests made with it.
resource "supabase_apikey" "browser" {
  project_ref = "mayuaycdtijbctgqbycg"
  name        = "browser"
  type        = "publishable"
}
