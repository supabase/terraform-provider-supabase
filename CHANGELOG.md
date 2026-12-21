## 1.13.0 (December 21, 2026)

NOTES:

* Update to go 1.26.12 ([#488](https://github.com/supabase/terraform-provider-supabase/pull/488))
* resource/supabase_branch: Deprecate `database.password` and `database.jwt_secret`. They are stored in Terraform state in plaintext and will be removed in a future major version. Use the `supabase_branch` ephemeral resource instead ([#539](https://github.com/supabase/terraform-provider-supabase/pull/539))

FEATURES:

* **New Ephemeral Resource:** `supabase_branch` ([#533](https://github.com/supabase/terraform-provider-supabase/pull/533))

ENHANCEMENTS:

* resource/supabase_edge_function: Add verify_jwt argument ([#487](https://github.com/supabase/terraform-provider-supabase/pull/487))
* resource/supabase_branch: Increase the default `create` timeout from `5m` to `10m` ([#526](https://github.com/supabase/terraform-provider-supabase/pull/526))
* resource/supabase_project, resource/supabase_branch: Reject a `region` the provider doesn't know about at plan time, with an error that lists the valid regions ([#527](https://github.com/supabase/terraform-provider-supabase/pull/527))
* resource/supabase_project: Increase the default `create` timeout from `5m` to `30m`, and the `update` and `delete` timeouts from `5m` to `10m` ([#529](https://github.com/supabase/terraform-provider-supabase/pull/529))
* resource/supabase_third_party_auth: Increase the default `create` timeout from `5m` to `10m` ([#531](https://github.com/supabase/terraform-provider-supabase/pull/531))
* resource/supabase_settings: Increase the default `create` and `update` timeouts from `5m` to `10m` ([#532](https://github.com/supabase/terraform-provider-supabase/pull/532))

BUG FIXES:

* docs: Render the Import section of each resource as prose, with an import block and a terraform import command, instead of shell comments ([#489](https://github.com/supabase/terraform-provider-supabase/pull/489))
* resource/supabase_project: Reject legacy_api_keys_enabled = false at plan time when creating a project, because new projects start with the legacy API keys disabled and the create otherwise failed after the project existed ([#490](https://github.com/supabase/terraform-provider-supabase/pull/490))
* resource/supabase_settings: Preserve empty `network.restrictions` (`[]` instead of `null`) and configured CIDR ordering across refreshes. Configuring `network` now requires `restrictions` to be set (use `[]` instead of omitting it) and rejects duplicate CIDRs (remove duplicates, including equivalent IPv6 forms). ([#492](https://github.com/supabase/terraform-provider-supabase/pull/492))
* resource/supabase_project: Replace the project when `region` or `organization_id` changes, instead of an in-place update that failed at apply after sending any name or password change in the same run ([#495](https://github.com/supabase/terraform-provider-supabase/pull/495))
* resource/supabase_edge_function: Fix the plan and apply errors when `import_map` or an entry in `static_files` comes from another resource and is not known until apply ([#511](https://github.com/supabase/terraform-provider-supabase/pull/511))
* resource/supabase_settings: Check `network` restrictions at plan time and report every invalid entry, instead of failing partway through apply. Entries the API rejects, such as `203.0.113.1/24` with host bits set or an IPv4-mapped IPv6 network, now fail at plan, and private networks, which the API accepts, are no longer rejected ([#513](https://github.com/supabase/terraform-provider-supabase/pull/513))
* resource/supabase_project: Retry destroy for up to a minute when the API reports `Missing required permission(s)`, instead of failing. With `force_destroy`, this retry and the retry for a project that is not ready for deletion now both stop at the `delete` timeout ([#518](https://github.com/supabase/terraform-provider-supabase/pull/518))
* resource/supabase_edge_function_secrets: Reject duplicate secret names in `secrets` at plan time. Previously duplicate names with different values were accepted, and it was undefined which value the project would use ([#519](https://github.com/supabase/terraform-provider-supabase/pull/519))
* resource/supabase_branch: Retry creating the branch until the `create` timeout when the API reports `Failed to insert preview branch`, which happens shortly after the parent project is created or branching is enabled, instead of failing ([#525](https://github.com/supabase/terraform-provider-supabase/pull/525))
* resource/supabase_project: Retry a database password update for up to a minute when the API loses its connection to the project database, instead of failing ([#542](https://github.com/supabase/terraform-provider-supabase/pull/542))

## 1.12.1 (December 8, 2026)

BUG FIXES:

* resource/supabase_branch: Wait for the branch to be healthy before saving state ([#473](https://github.com/supabase/terraform-provider-supabase/pull/473))
* resource/supabase_settings: Replace the resource when `project_ref` changes ([#475](https://github.com/supabase/terraform-provider-supabase/pull/475))
* resource/supabase_apikey: Replace the key when `project_ref` changes ([#476](https://github.com/supabase/terraform-provider-supabase/pull/476))
* resource/supabase_branch: Replace the branch when `parent_project_ref` changes ([#477](https://github.com/supabase/terraform-provider-supabase/pull/477))
* resource/supabase_settings: Remove the resource from state when its project is deleted ([#478](https://github.com/supabase/terraform-provider-supabase/pull/478))
* resource/supabase_branch: Fix and test import ([#479](https://github.com/supabase/terraform-provider-supabase/pull/479))
* resource/supabase_project: Document in the Import section password risk ([#480](https://github.com/supabase/terraform-provider-supabase/pull/480))


## 1.12.0 (December 7, 2026)

NOTES:

* Update Go to 1.26.11 ([#398](https://github.com/supabase/terraform-provider-supabase/pull/398))
* move to the Supabase-standard MIT license ([#418](https://github.com/supabase/terraform-provider-supabase/pull/418))
* resource/supabase_third_party_auth: Deprecate `custom_jwks`. Supabase stores it but doesn't use it to verify tokens. Use `jwks_url` instead ([#446](https://github.com/supabase/terraform-provider-supabase/pull/446))

ENHANCEMENTS:

* resource/supabase_settings: Wait only for the services behind the settings being written, so an unrelated service such as Realtime no longer blocks an apply ([#437](https://github.com/supabase/terraform-provider-supabase/pull/437))
* resource/supabase_third_party_auth: Describe every attribute, and add an example for each supported provider ([#441](https://github.com/supabase/terraform-provider-supabase/pull/441))
* resource/supabase_third_party_auth: Check at plan time that `oidc_issuer_url` is an HTTPS URL and `jwks_url` an HTTP or HTTPS URL ([#445](https://github.com/supabase/terraform-provider-supabase/pull/445))
* provider: Retry any request that gets a 429 from the Management API for up to 2 minutes, following `Retry-After`, instead of failing writes straight away ([#453](https://github.com/supabase/terraform-provider-supabase/pull/453))
* resource/supabase_apikey: Check at plan time that `name` has 4 to 64 lowercase letters, digits and underscores, and is not `anon` or `service_role` ([#454](https://github.com/supabase/terraform-provider-supabase/pull/454))
* resource/supabase_apikey: Add `type` to create publishable keys ([#455](https://github.com/supabase/terraform-provider-supabase/pull/455))
* resource/supabase_project: Add `force_destroy` argument ([#459](https://github.com/supabase/terraform-provider-supabase/pull/459))
* resource/supabase_project: Add write-only `database_password_wo` and `database_password_wo_version` to keep the database password out of state ([#364](https://github.com/supabase/terraform-provider-supabase/pull/364))

BUG FIXES:

* resource/supabase_settings, resource/supabase_third_party_auth: Apply `timeouts` to the whole operation instead of to each wait separately ([#438](https://github.com/supabase/terraform-provider-supabase/pull/438))
* resource/supabase_settings: Keep waiting for services that report unhealthy until the timeout, instead of failing within seconds ([#436](https://github.com/supabase/terraform-provider-supabase/pull/436))
* resource/supabase_third_party_auth: Store a JWKS that includes private or symmetric key material as null with a warning, instead of failing create and every later refresh ([#442](https://github.com/supabase/terraform-provider-supabase/pull/442))
* resource/supabase_apikey, resource/supabase_branch: Remove the resource from state when it no longer exists, instead of failing on refresh ([#391](https://github.com/supabase/terraform-provider-supabase/pull/391))
* resource/supabase_project: Remove from state when missing on refresh ([#426](https://github.com/supabase/terraform-provider-supabase/pull/426))
* resource/supabase_apikey: Stop creating a publishable key named `default` when creating a key in a project that has none ([#454](https://github.com/supabase/terraform-provider-supabase/pull/454))
* resource/supabase_apikey: Clear the description when it is removed from the configuration, instead of failing the apply ([#454](https://github.com/supabase/terraform-provider-supabase/pull/454))
* resource/supabase_project: Fix creating, refreshing and importing a project with `instance_size = "nano"`. A project with no compute add-on now reads as `nano` ([#460](https://github.com/supabase/terraform-provider-supabase/pull/460))
* resource/supabase_settings: Keep the configured `hook_before_user_created_secrets`, `hook_after_user_created_secrets` and `nimbus_oauth_client_secret` in `auth` instead of failing the apply with an inconsistent result ([#461](https://github.com/supabase/terraform-provider-supabase/pull/461))
* resource/supabase_apikey: Keep a secret key's role on update instead of resetting `secret_jwt_template.role` to `service_role` ([#463](https://github.com/supabase/terraform-provider-supabase/pull/463))


## 1.11.1 (November 6, 2026)

NOTES:

* Bump Go to 1.26 and add a Go language policy ([#379](https://github.com/supabase/terraform-provider-supabase/pull/379))

ENHANCEMENTS:

* provider: Improve client telemetry headers ([#387](https://github.com/supabase/terraform-provider-supabase/pull/387))

BUG FIXES:

* resource/supabase_apikey: Include `description` when creating keys ([#361](https://github.com/supabase/terraform-provider-supabase/pull/361))
* resource/supabase_settings: Keep read-only storage keys out of state ([#388](https://github.com/supabase/terraform-provider-supabase/pull/388))

## 1.11.0 (September 2, 2026)

ENHANCEMENTS:

* provider: Validate and trim `SUPABASE_API_ENDPOINT` ([#352](https://github.com/supabase/terraform-provider-supabase/pull/352))

BUG FIXES:

* resource/supabase_settings: Forward every Postgres parameter in database settings ([#356](https://github.com/supabase/terraform-provider-supabase/pull/356))

## 1.10.1 (July 29, 2026)

FEATURES:

* **New Resource:** `supabase_third_party_auth` ([#334](https://github.com/supabase/terraform-provider-supabase/pull/334))

ENHANCEMENTS:

* resource/supabase_settings: Add `ssl_enforcement` support ([#320](https://github.com/supabase/terraform-provider-supabase/pull/320))
* resource/supabase_branch: Support declaring persistent branches ([#339](https://github.com/supabase/terraform-provider-supabase/pull/339))

BUG FIXES:

* resource/supabase_apikey: Enforce API key naming convention ([#322](https://github.com/supabase/terraform-provider-supabase/pull/322))
* resource/supabase_settings: Preserve Apple additional client IDs state ([#341](https://github.com/supabase/terraform-provider-supabase/pull/341))
* resource/supabase_branch: Fix default branch creation ([#338](https://github.com/supabase/terraform-provider-supabase/pull/338))
* resource/supabase_branch: Wait for branch project refs via the branches endpoint ([#348](https://github.com/supabase/terraform-provider-supabase/pull/348))

## 1.9.1 (May 15, 2026)

ENHANCEMENTS:

* resource/supabase_project: Add timeouts for create/update ([#278](https://github.com/supabase/terraform-provider-supabase/pull/278))
* resource/supabase_settings: Add timeouts for create/update ([#278](https://github.com/supabase/terraform-provider-supabase/pull/278))

BUG FIXES:

* resource/supabase_settings: Add external X secret to sensitive fields copied into state ([#312](https://github.com/supabase/terraform-provider-supabase/pull/312))
* resource/supabase_settings: Stop a disabled Data API from blocking changes ([#306](https://github.com/supabase/terraform-provider-supabase/pull/306))
* provider: Retry transient GET failures during `terraform refresh` ([#309](https://github.com/supabase/terraform-provider-supabase/pull/309))

## 1.9.0 (April 8, 2026)

FEATURES:

* **New Data Source:** `supabase_network_bans` ([#303](https://github.com/supabase/terraform-provider-supabase/pull/303))

## 1.8.2 (March 31, 2026)

FEATURES:

* **New Resource:** `supabase_edge_function_secrets` ([#298](https://github.com/supabase/terraform-provider-supabase/pull/298))

ENHANCEMENTS:

* provider: Add parameter validation and logging ([#290](https://github.com/supabase/terraform-provider-supabase/pull/290))
* resource/supabase_edge_function: Add import support with source download ([#285](https://github.com/supabase/terraform-provider-supabase/pull/285))
* resource/supabase_apikey: Support importing an API key by name ([#296](https://github.com/supabase/terraform-provider-supabase/pull/296))

BUG FIXES:

* provider: Trim whitespace from access token to prevent invalid header errors ([#292](https://github.com/supabase/terraform-provider-supabase/pull/292))
* provider: Fix token set in environment variable not being used ([#294](https://github.com/supabase/terraform-provider-supabase/pull/294))

## 1.7.0 (February 12, 2026)

FEATURES:

* **New Resource:** `supabase_edge_function` ([#270](https://github.com/supabase/terraform-provider-supabase/pull/270))

ENHANCEMENTS:

* resource/supabase_project: Add support for toggling legacy API keys ([#271](https://github.com/supabase/terraform-provider-supabase/pull/271))

BUG FIXES:

* resource/supabase_settings: Preserve user config values when the API returns null ([#268](https://github.com/supabase/terraform-provider-supabase/pull/268))
* resource/supabase_settings: Apply settings after project create ([#272](https://github.com/supabase/terraform-provider-supabase/pull/272))

## 1.6.2 (January 29, 2026)

ENHANCEMENTS:

* resource/supabase_project: Allow changing the database password ([#266](https://github.com/supabase/terraform-provider-supabase/pull/266))
* resource/supabase_project: Allow updating the project name ([#267](https://github.com/supabase/terraform-provider-supabase/pull/267))

BUG FIXES:

* resource/supabase_project: Add retry to network settings update ([#262](https://github.com/supabase/terraform-provider-supabase/pull/262))
* resource/supabase_settings: Add retry to network settings update ([#262](https://github.com/supabase/terraform-provider-supabase/pull/262))

## 1.6.1 (December 11, 2025)

BUG FIXES:

* resource/supabase_project: Populate `organization_slug` in project create request ([#265](https://github.com/supabase/terraform-provider-supabase/pull/265))

## 1.6.0 (December 11, 2025)

FEATURES:

* **New Resource:** `supabase_apikey` ([#256](https://github.com/supabase/terraform-provider-supabase/pull/256))

ENHANCEMENTS:

* resource/supabase_project: Allow updating a project's instance size ([#255](https://github.com/supabase/terraform-provider-supabase/pull/255))
* resource/supabase_settings: Add storage settings support ([#260](https://github.com/supabase/terraform-provider-supabase/pull/260))

BUG FIXES:

* Fix low risk command injection in release action ([#230](https://github.com/supabase/terraform-provider-supabase/pull/230))
* resource/supabase_settings: Respect `lifecycle.ignore_changes` ([#258](https://github.com/supabase/terraform-provider-supabase/pull/258))
* resource/supabase_settings: Keep `smtp_pass` consistent in auth config ([#257](https://github.com/supabase/terraform-provider-supabase/pull/257))

## 1.5.1 (January 9, 2025)

BUG FIXES:

* data-source/supabase_apikeys: Rename project ref attribute for consistency ([#216](https://github.com/supabase/terraform-provider-supabase/pull/216))

## 1.5.0 (January 8, 2025)

FEATURES:

* **New Data Source:** `supabase_apikeys` ([#212](https://github.com/supabase/terraform-provider-supabase/pull/212))

BUG FIXES:

* resource/supabase_project: Update types to match published API types ([#214](https://github.com/supabase/terraform-provider-supabase/pull/214))

## 1.4.2 (November 2, 2024)

BUG FIXES:

* resource/supabase_settings: Override all sensitive auth config fields ([#187](https://github.com/supabase/terraform-provider-supabase/pull/187))

## 1.4.1 (September 17, 2024)

BUG FIXES:

* resource/supabase_settings: Ignore masked SMTP password in auth config ([#157](https://github.com/supabase/terraform-provider-supabase/pull/157))

## 1.4.0 (May 3, 2024)

ENHANCEMENTS:

* resource/supabase_project: Support configuring instance size ([#75](https://github.com/supabase/terraform-provider-supabase/pull/75))
* resource/supabase_settings: Support configuring network restrictions ([#76](https://github.com/supabase/terraform-provider-supabase/pull/76))

## 1.3.0 (April 5, 2024)

ENHANCEMENTS:

* resource/supabase_settings: Support configuring database settings ([#56](https://github.com/supabase/terraform-provider-supabase/pull/56))

## 1.2.0 (March 28, 2024)

FEATURES:

* **New Data Source:** `supabase_pooler` ([#54](https://github.com/supabase/terraform-provider-supabase/pull/54))

## 1.1.3 (March 1, 2024)

BUG FIXES:

* Fix workflow permission for publishing draft release

## 1.1.2 (February 13, 2024)

BUG FIXES:

* data-source/supabase_branch: Return empty list when branching is disabled ([29c9f93](https://github.com/supabase/terraform-provider-supabase/commit/29c9f9316c8cc6c1f6932f75dffd0f2b3875a088))

## 1.1.1 (February 13, 2024)

BUG FIXES:

* data-source/supabase_branch: Return empty list when no branch exists ([ca68e2e](https://github.com/supabase/terraform-provider-supabase/commit/ca68e2e383e0aa00a7bc16cd92a2953e7c4f32a6))

## 1.1.0 (February 13, 2024)

FEATURES:

* **New Resource:** `supabase_branch` ([#19](https://github.com/supabase/terraform-provider-supabase/pull/19))

## 1.0.0 (February 8, 2024)

FEATURES:

* **New Data Source:** `supabase_branch` ([#2](https://github.com/supabase/terraform-provider-supabase/pull/2))
* **New Resource:** `supabase_project` ([#6](https://github.com/supabase/terraform-provider-supabase/pull/6))
* **New Resource:** `supabase_settings` ([#2](https://github.com/supabase/terraform-provider-supabase/pull/2))

ENHANCEMENTS:

* provider: Implement basic provider for project settings ([#2](https://github.com/supabase/terraform-provider-supabase/pull/2))
* resource/supabase_settings: Support auth config ([#16](https://github.com/supabase/terraform-provider-supabase/pull/16))

