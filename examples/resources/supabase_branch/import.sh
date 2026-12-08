# Branches can be imported using the parent project reference and the branch ID,
# separated by a '/'.
#
# - project_ref: The reference of the parent project. Found in the Supabase
#   dashboard under Project Settings -> General, or in the project's URL:
#   https://supabase.com/dashboard/project/<project_ref>
# - branch_id: The UUID of the branch. Run `supabase branches list` to find it.
terraform import supabase_branch.development <project_ref>/<branch_id>
