resource "supabase_migration" "create_widgets" {
  project_ref = "abcdefghijklmnopqrst"
  name        = "create_widgets_table"
  query       = <<-SQL
    create table if not exists public.widgets (
      id bigint generated always as identity primary key,
      name text not null
    );
  SQL
  rollback    = "drop table if exists public.widgets;"
}

# Migrations run in the order they are applied, so later migrations depend on earlier ones.
resource "supabase_migration" "widgets_rls" {
  project_ref = "abcdefghijklmnopqrst"
  name        = "widgets_rls"
  query       = "alter table public.widgets enable row level security;"

  depends_on = [supabase_migration.create_widgets]
}
