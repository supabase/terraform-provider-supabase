# Lists the IPv4 addresses that are currently banned from connecting to the
# project's database.
data "supabase_network_bans" "current" {
  project_ref = "mayuaycdtijbctgqbycg"
}

output "banned_ipv4_addresses" {
  value = data.supabase_network_bans.current.banned_ipv4_addresses
}
