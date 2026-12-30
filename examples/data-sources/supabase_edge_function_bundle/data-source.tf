# Bundles supabase/functions/hello/index.ts with the modules it imports, such as
# ../_shared/cors.ts, its deno.json and deno.lock, and the templates it reads at runtime.
data "supabase_edge_function_bundle" "hello" {
  source_dir = "${path.module}/supabase/functions"
  entrypoint = "hello/index.ts"
  include = [
    "hello/templates/**",
  ]
}

resource "supabase_edge_function" "hello" {
  project_ref = "mayuaycdtijbctgqbycg"
  slug        = "hello"
  bundle      = data.supabase_edge_function_bundle.hello
}
