# Projects can be imported using the project reference.
#
# - project_ref: Found in the Supabase dashboard under Project Settings -> General,
#   or in the project's URL: https://supabase.com/dashboard/project/<project_ref>
#
# The API doesn't return the database password, so it isn't imported. The first
# apply after import sends the configured `database_password` or
# `database_password_wo` to the API. Set it to the project's existing password to
# avoid disrupting clients.
terraform import supabase_project.production <project_ref>
